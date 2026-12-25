package editor

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
)

// everything returns all rows that steps can contain.
func everything(t *testing.T, s *Store) map[rowKey][]any {
	t.Helper()
	var all undoScope
	for table, ids := range map[string]*[]int64{"arrangement": &all.arrangements, "song": &all.songs, "person": &all.persons} {
		rows, err := s.db.Query(`SELECT id FROM ` + table)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			*ids = append(*ids, id)
		}
		rows.Close()
	}
	state, err := capture(context.Background(), s.db, all)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func equalState(a, b map[rowKey][]any) bool { return maps.EqualFunc(a, b, sameRow) }

// difference lists the rows that are not the same, for the failure message.
func difference(a, b map[rowKey][]any) (d []rowChange) {
	for k := range a {
		if !sameRow(a[k], b[k]) {
			d = append(d, rowChange{k, a[k], b[k]})
		}
	}
	for k := range b {
		if a[k] == nil {
			d = append(d, rowChange{k, nil, b[k]})
		}
	}
	return d
}

func mustUndo(t *testing.T, s *Store, step int64) *UndoResult {
	t.Helper()
	res, err := s.Undo(context.Background(), step, "t")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// Every kind of change: undo brings back exactly the old rows, redo exactly the new ones, twice.
func TestUndoRedo(t *testing.T) {
	genre, no := "Rock", false
	edit := func(id int64, fn func(d *SongDetail)) func(context.Context, *Store) error {
		return func(ctx context.Context, s *Store) error {
			d, err := s.GetSong(ctx, id)
			if err != nil {
				return err
			}
			fn(d)
			_, err = s.SaveSong(ctx, d, "t")
			return err
		}
	}
	for name, change := range map[string]func(context.Context, *Store) error{
		"fields and work": edit(1, func(d *SongDetail) { d.DurationSec, d.Genre, d.Artist, d.Comment = 99, "Neu", "Robbie W.", "x" }),
		"swap casts":      edit(3, func(d *SongDetail) { d.Casts[0], d.Casts[1] = d.Casts[1], d.Casts[0] }),
		"remove first cast (pinned by a setlist)": edit(3, func(d *SongDetail) { d.Casts = d.Casts[1:] }),
		"add cast in front": edit(3, func(d *SongDetail) {
			d.Casts = append([]Cast{{Mode: "all", Guitar: "D"}}, d.Casts...)
		}),
		"singers": edit(3, func(d *SongDetail) { d.Casts[0].Singers = append([]int64{3}, d.Casts[0].Singers...) }),
		"readiness, transitions, files": edit(3, func(d *SongDetail) {
			d.Readiness, d.TransitionsTo, d.Audio, d.Lyrics = map[string]string{"5": "no"}, []int64{4, 5}, "neu.mp3", ""
		}),
		"lyrics": edit(4, func(d *SongDetail) {
			d.LyricsTexts = []LyricsRef{{ID: 901}, {ID: 900}}
			d.Casts[0].LyricsID = 900
		}),
		"remove lyrics": edit(4, func(d *SongDetail) { d.LyricsTexts = d.LyricsTexts[:1] }),
		"other work":    edit(3, func(d *SongDetail) { d.SongID, d.SongTitle = 0, "Ganz neu" }),
		"join work": edit(3, func(d *SongDetail) {
			d.SongID, d.Artist, d.SongTitle, d.Variant = 0, "Robbie Williams", "Angels", "Rock"
		}),
		"create": func(ctx context.Context, s *Store) error {
			_, err := s.SaveSong(ctx, &SongDetail{SongTitle: "Neu", Active: true, Casts: []Cast{{Mode: "persons", Singers: []int64{1, 2}}},
				TransitionsTo: []int64{1}, Readiness: map[string]string{"5": "yes"}}, "t")
			return err
		},
		"delete": func(ctx context.Context, s *Store) error { return s.DeleteSong(ctx, 4, "t") },
		"bulk": func(ctx context.Context, s *Store) error {
			_, err := s.BulkUpdate(ctx, []int64{1, 3, 5}, BulkChange{Genre: &genre, Active: &no, Readiness: map[string]string{"5": "yes", "6": ""}}, "t")
			return err
		},
		"bulk delete": func(ctx context.Context, s *Store) error {
			_, err := s.BulkDelete(ctx, []int64{1, 2, 3, 4, 5}, "t")
			return err
		},
		"person": func(ctx context.Context, s *Store) error {
			color, print := "#123456", "#654321"
			_, err := s.SavePerson(ctx, &PersonDetail{ID: 5, Name: "Paula B.", Active: false, Roles: []string{"bass", "drums"}, Color: &color, PrintColor: &print}, "t")
			return err
		},
		"delete substitute": func(ctx context.Context, s *Store) error { return s.DeletePerson(ctx, 5, "t") },
		"delete person":     func(ctx context.Context, s *Store) error { return s.DeletePerson(ctx, 8, "t") },
		"new person": func(ctx context.Context, s *Store) error {
			_, err := s.SavePerson(ctx, &PersonDetail{Name: "Neue", Active: true, Roles: []string{"bass"}}, "t")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s := NewStore(openDemo(t))
			d, _ := s.GetSong(ctx, 3)
			pin := d.Casts[0].ID
			if _, err := s.Create(ctx, &Setlist{Gig: Gig{Date: "2026-12-24"}, Sections: []Section{{Kind: "set", Name: "Set 1",
				Entries: []Entry{{ArrangementID: 3, CastID: &pin}}}}}, "t"); err != nil {
				t.Fatal(err)
			}
			// Song 4 has everything a delete could lose.
			for _, q := range []string{`INSERT INTO lyrics(id, title, content_html) VALUES (900, 'L', 'x')`,
				`INSERT INTO lyrics(id, title, content_html) VALUES (901, 'L2', 'x')`,
				`INSERT INTO arrangement_lyrics VALUES (4, 900, 1), (4, 901, 2)`,
				`UPDATE arrangement_cast SET lyrics_id = 901 WHERE arrangement_id = 4`,
				`INSERT INTO sheet(id, title, content_html) VALUES (900, 'N', 'x')`,
				`INSERT INTO arrangement_sheet(arrangement_id, sheet_id) VALUES (4, 900)`,
				`INSERT OR IGNORE INTO transition(from_arrangement_id, to_arrangement_id, note) VALUES (3, 4, 'n'), (4, 5, NULL)`,
				`INSERT OR REPLACE INTO arrangement_readiness(arrangement_id, person_id, readiness, note) VALUES (4, 5, 'prep', 'n')`,
				`INSERT INTO person(id, name, notes, color) VALUES (8, 'Unused', 'n', '#123456')`, `INSERT INTO person_role VALUES (8, 'keys')`,
				`INSERT INTO gig_participant(gig_id, person_id, attendance) SELECT min(id), 8, 'open' FROM gig`, // the same as no entry
				// Paula (5) sings alone in a pinned cast and along in another one, and stood in at a past gig.
				`INSERT INTO gig(id, date) VALUES (900, '2020-12-24')`,
				`INSERT INTO gig_participant(gig_id, person_id, is_substitute, role, replaces_person_id) VALUES (900, 5, 1, 'vocal', 1)`,
				`INSERT INTO gig_participant(gig_id, person_id, is_substitute, role, replaces_person_id) VALUES (900, 6, 1, 'vocal', 5)`,
				`INSERT INTO arrangement_cast(id, arrangement_id, priority) VALUES (900, 1, 90)`, `INSERT INTO arrangement_cast_singer VALUES (900, 5, 1)`,
				`INSERT INTO setlist_entry(section_id, position, arrangement_id, cast_id) SELECT min(id), 90, 1, 900 FROM setlist_section`,
				`INSERT INTO arrangement_cast_singer VALUES (1, 5, 9)`} {
				if _, err := s.db.Exec(q); err != nil {
					t.Fatal(q, err)
				}
			}
			before := everything(t, s)
			var step int64
			if err := change(WithStep(ctx, &step), s); err != nil {
				t.Fatal(err)
			}
			after := everything(t, s)
			if step == 0 || equalState(before, after) {
				t.Fatal("nothing recorded")
			}
			for range 2 {
				step = mustUndo(t, s, step).Step
				if now := everything(t, s); !equalState(before, now) {
					t.Fatalf("undo: %v", difference(before, now))
				}
				step = mustUndo(t, s, step).Step
				if now := everything(t, s); !equalState(after, now) {
					t.Fatalf("redo: %v", difference(after, now))
				}
			}
		})
	}
}

func TestUndoLimits(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	save := func(id int64, fn func(d *SongDetail)) (step int64) {
		t.Helper()
		d, err := s.GetSong(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		fn(d)
		if _, err := s.SaveSong(WithStep(ctx, &step), d, "t"); err != nil {
			t.Fatal(err)
		}
		return step
	}
	if step := save(3, func(d *SongDetail) {}); step != 0 {
		t.Fatal("saving without a change is no step")
	}

	// Someone else changes another field: it stays. The same field: refused, nothing changes.
	step := save(3, func(d *SongDetail) { d.Solos = "A" })
	save(3, func(d *SongDetail) { d.StartBy = "Tim" })
	res := mustUndo(t, s, step)
	if d, _ := s.GetSong(ctx, 3); d.Solos == "A" || d.StartBy != "Tim" || !slices.Equal(res.Songs, []int64{3}) {
		t.Fatalf("%+v %+v", d, res)
	}
	step = save(3, func(d *SongDetail) { d.Solos, d.Comment = "B", "B" })
	save(3, func(d *SongDetail) { d.Solos = "C" })
	if _, err := s.Undo(ctx, step, "t"); !errors.Is(err, ErrStepConflict) {
		t.Fatal(err)
	}
	if d, _ := s.GetSong(ctx, 3); d.Solos != "C" || d.Comment != "B" {
		t.Fatalf("%+v", d)
	}

	// Only own steps, each once.
	step = save(3, func(d *SongDetail) { d.Solos = "D" })
	if _, err := s.Undo(ctx, step, "other"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	mustUndo(t, s, step)
	if _, err := s.Undo(ctx, step, "t"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}

	// A new song that is in a setlist by now stays.
	id, err := s.SaveSong(WithStep(ctx, &step), &SongDetail{SongTitle: "Neu", Active: true}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, &Setlist{Gig: Gig{Date: "2026-12-24"}, Sections: []Section{{Kind: "set", Name: "Set 1",
		Entries: []Entry{{ArrangementID: id}}}}}, "t"); err != nil {
		t.Fatal(err)
	}
	var ve ValidationError
	if _, err := s.Undo(ctx, step, "t"); !errors.As(err, &ve) {
		t.Fatal(err)
	}

	// The MP3 scan replaced the new file entry by an existing one.
	step = save(3, func(d *SongDetail) { d.Audio = "umbenannt.mp3" })
	for _, q := range []string{`INSERT INTO media_file(id, kind, legacy_ref) VALUES (900, 'audio', 'da.mp3')`,
		`UPDATE arrangement SET audio_file_id = 900 WHERE id = 3`, `DELETE FROM media_file WHERE legacy_ref = 'umbenannt.mp3'`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	mustUndo(t, s, step)
}

// Lyrics deleted in the lyrics editor since do not keep a step from being undone.
func TestUndoDeletedLyrics(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	if _, err := s.db.Exec(`INSERT INTO lyrics(id, title, content_html) VALUES (900, 'A', ''), (901, 'B', '')`); err != nil {
		t.Fatal(err)
	}
	save := func(texts []LyricsRef, chosen int64) (step int64) {
		t.Helper()
		d, err := s.GetSong(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		d.LyricsTexts, d.Casts[0].LyricsID = texts, chosen
		if _, err := s.SaveSong(WithStep(ctx, &step), d, "t"); err != nil {
			t.Fatal(err)
		}
		return step
	}
	save([]LyricsRef{{ID: 900}}, 900)
	step := save([]LyricsRef{{ID: 901}}, 901)
	if _, err := s.db.Exec(`DELETE FROM lyrics`); err != nil {
		t.Fatal(err)
	}
	mustUndo(t, s, step)
	if d, _ := s.GetSong(ctx, 3); len(d.LyricsTexts) != 0 || d.Casts[0].LyricsID != 0 {
		t.Fatalf("%+v", d)
	}
}

// Undoing the deletion of a song brings back what people marked for practicing.
func TestUndoPracticeMarks(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	m := PracticeMark{SongID: 3, Name: "Chorus", StartMS: 1000, EndMS: 9000}
	if err := s.AddMark(ctx, 7, &m); err != nil {
		t.Fatal(err)
	}
	var step int64
	if err := s.DeleteSong(WithStep(ctx, &step), 3, "t"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Marks(ctx, 7); len(list) != 0 {
		t.Fatalf("left over: %+v", list)
	}
	mustUndo(t, s, step)
	if list, _ := s.Marks(ctx, 7); !slices.Equal(list, []PracticeMark{m}) {
		t.Fatalf("after undo: %+v", list)
	}
}
