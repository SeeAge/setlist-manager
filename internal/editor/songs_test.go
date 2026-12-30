package editor

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSongCRUD(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))

	// Black Velvet (id 3): 1. Lena, 2. Mia.
	d, err := s.GetSong(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if d.Artist != "Alannah Myles" || len(d.Casts) != 2 || d.Casts[0].Singers[0] != 2 || d.Lyrics != "Black Velvet, Alannah Myles" {
		t.Fatalf("unexpected %+v", d)
	}
	oldFirst := d.Casts[0].ID

	// Swap 1. and 2. singer, add readiness and a transition, change the work.
	d.Casts[0], d.Casts[1] = d.Casts[1], d.Casts[0]
	d.Readiness = map[string]string{"5": "prep"}
	d.TransitionsTo = []int64{4}
	d.BPM = 92
	d.Comment = "Akustikgeeignet"
	if _, err := s.SaveSong(ctx, d, "test"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetSong(ctx, 3)
	if got.Casts[0].Singers[0] != 1 || got.Casts[1].ID != oldFirst || got.Casts[1].Priority != 2 {
		t.Fatalf("casts not swapped: %+v", got.Casts)
	}
	if got.Readiness["5"] != "prep" || len(got.TransitionsTo) != 1 || got.BPM != 92 || !got.AcousticOK {
		t.Fatalf("not saved: %+v", got)
	}

	// Stale updatedAt -> conflict.
	d.UpdatedAt = "2000-01-01 00:00:00"
	if _, err := s.SaveSong(ctx, d, "test"); !errors.Is(err, ErrSongConflict) {
		t.Fatalf("want conflict, got %v", err)
	}

	// New variant of an existing work: found by artist + title, stage title derived.
	nv := &SongDetail{Artist: "Alannah Myles", SongTitle: "Black Velvet", Variant: "Akustik", Active: true, GemaRelevant: true,
		DurationSec: 250, Lyrics: "Black Velvet, Alannah Myles.docx",
		Casts: []Cast{{Mode: "persons", Singers: []int64{3, 4}, Guitar: "E"}}}
	id, err := s.SaveSong(ctx, nv, "test")
	if err != nil {
		t.Fatal(err)
	}
	created, _ := s.GetSong(ctx, id)
	if created.Title != "Black Velvet (Akustik)" || created.SongID != got.SongID || len(created.Siblings) != 1 ||
		created.Lyrics != "Black Velvet, Alannah Myles" || created.Casts[0].Singers[1] != 4 {
		t.Fatalf("new variant: %+v", created)
	}

	// Duplicate stage title.
	dup := &SongDetail{SongTitle: "Black Velvet", Variant: "Akustik"}
	if _, err := s.SaveSong(ctx, dup, "test"); err == nil {
		t.Fatal("duplicate title accepted")
	}
	// Cast without singers.
	bad := &SongDetail{SongTitle: "Neu", Casts: []Cast{{Mode: "persons"}}}
	var ve ValidationError
	if _, err := s.SaveSong(ctx, bad, "test"); !errors.As(err, &ve) {
		t.Fatalf("want validation error, got %v", err)
	}

	// Delete: the new one goes, the work stays (Black Velvet still uses it).
	if err := s.DeleteSong(ctx, id, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSong(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still there: %v", err)
	}
	if _, err := s.GetSong(ctx, 3); err != nil {
		t.Fatal(err)
	}
}

func TestSongSetlists(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	unused, err := s.GetSong(ctx, 3)
	if err != nil || unused.UsedIn != 0 || unused.Setlists == nil || len(unused.Setlists) != 0 {
		t.Fatalf("unused song: %+v, %v", unused, err)
	}
	song := []Entry{{ArrangementID: 3}}
	create := func(date string, sections ...Section) int64 {
		t.Helper()
		id, err := s.Create(ctx, &Setlist{Gig: Gig{Date: date}, Sections: sections}, "test")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	newer := create("2026-12-24", Section{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 3}, {ArrangementID: 1}, {ArrangementID: 3}}},
		Section{Kind: "reserve", Name: "Reserve", Entries: song})
	older := create("2026-05-01", Section{Kind: "set", Name: "Set 1"}, Section{Kind: "set", Name: "Set 2", Entries: song})
	create("2026-06-01", Section{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 1}}})

	d, err := s.GetSong(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []SetlistRef{
		{ID: newer, Name: "26-12-24", Date: "2026-12-24", Sections: []string{"Set 1", "Reserve"}},
		{ID: older, Name: "26-05-01", Date: "2026-05-01", Sections: []string{"Set 2"}},
	}
	if d.UsedIn != 2 || !reflect.DeepEqual(d.Setlists, want) {
		t.Fatalf("got %d %+v, want %+v", d.UsedIn, d.Setlists, want)
	}
}

func TestDeleteSongUsedInSetlist(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	sl := &Setlist{Gig: Gig{Date: "2026-12-24"}, Sections: []Section{{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 3}}}}}
	if _, err := s.Create(ctx, sl, "test"); err != nil {
		t.Fatal(err)
	}
	var ve ValidationError
	if err := s.DeleteSong(ctx, 3, "test"); !errors.As(err, &ve) {
		t.Fatalf("want refusal, got %v", err)
	}
	// Removing a pinned cast lets the setlist fall back to automatic.
	d, _ := s.GetSong(ctx, 3)
	pinned := d.Casts[1].ID
	sl2, _ := s.Get(ctx, 1)
	sl2.Sections[0].Entries[0].CastID = &pinned
	if _, err := s.Save(ctx, 1, sl2, "test"); err != nil {
		t.Fatal(err)
	}
	d.Casts = d.Casts[:1]
	if _, err := s.SaveSong(ctx, d, "test"); err != nil {
		t.Fatal(err)
	}
	sl3, _ := s.Get(ctx, 1)
	if sl3.Sections[0].Entries[0].CastID != nil {
		t.Fatal("pinned cast not reset")
	}
}

func TestPersons(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	id, err := s.SavePerson(ctx, &PersonDetail{Name: "Sabine", Active: true, Roles: []string{"vocal_f"}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SavePerson(ctx, &PersonDetail{Name: "Mia"}, "test"); err == nil {
		t.Fatal("duplicate name accepted")
	}
	list, _ := s.ListPersons(ctx)
	if len(list) != 8 {
		t.Fatalf("got %d persons", len(list))
	}
	for _, p := range list {
		if p.ID == id && (p.IsMember || len(p.Roles) != 1) {
			t.Fatalf("saved wrong: %+v", p)
		}
		if p.Name == "Ben" && p.Songs == 0 {
			t.Fatal("song count missing")
		}
	}
}

// The stage title always follows from work title and variant; a new work title renames all arrangements.
func TestStageTitleDerived(t *testing.T) {
	s, ctx := NewStore(openDemo(t)), context.Background()
	d, err := s.GetSong(ctx, 1) // Angels, sibling 2 = Angels (L)
	if err != nil {
		t.Fatal(err)
	}
	before := everything(t, s)
	other, _ := s.GetSong(ctx, 2)
	d.SongTitle, d.Variant, d.Title = "Engel", "Akustik", "ignored"
	var step int64
	if _, err := s.SaveSong(WithStep(ctx, &step), d, "t"); err != nil {
		t.Fatal(err)
	}
	a, _ := s.GetSong(ctx, 1)
	b, _ := s.GetSong(ctx, 2)
	if a.Title != "Engel (Akustik)" || b.Title != "Engel (L)" {
		t.Fatalf("titles %q, %q", a.Title, b.Title)
	}
	// A form of the sibling opened before must not bring the old title back.
	other.UpdatedAt = "2000-01-01 00:00:00"
	if _, err := s.SaveSong(ctx, other, "t"); !errors.Is(err, ErrSongConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	mustUndo(t, s, step)
	if after := everything(t, s); !equalState(before, after) {
		t.Fatalf("undo: %v", difference(before, after))
	}
	// A rename that hits the title of another song changes nothing.
	d, _ = s.GetSong(ctx, 1)
	d.SongTitle = "Black Velvet"
	var ve ValidationError
	if _, err := s.SaveSong(ctx, d, "t"); !errors.As(err, &ve) {
		t.Fatalf("want validation error, got %v", err)
	}
	if after := everything(t, s); !equalState(before, after) {
		t.Fatal("failed save changed something")
	}
}

func TestPersonColors(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	find := func() PersonDetail {
		t.Helper()
		list, err := s.ListPersons(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			if p.Name == "Mia" {
				return p
			}
		}
		t.Fatal("Mia missing")
		return PersonDetail{}
	}
	save := func(color, print *string) error {
		p := find()
		p.Color, p.PrintColor = color, print
		_, err := s.SavePerson(ctx, &p, "test")
		return err
	}
	str := func(s string) *string { return &s }

	if err := save(str("#AABBCC"), str("#112233")); err != nil {
		t.Fatal(err)
	}
	if p := find(); *p.Color != "#aabbcc" || *p.PrintColor != "#112233" {
		t.Errorf("saved %q %q", *p.Color, *p.PrintColor)
	}
	// Without the fields (an older app) the colors stay.
	if err := save(nil, nil); err != nil {
		t.Fatal(err)
	}
	if p := find(); *p.Color != "#aabbcc" || *p.PrintColor != "#112233" {
		t.Errorf("not kept: %q %q", *p.Color, *p.PrintColor)
	}
	if err := save(str(""), nil); err != nil {
		t.Fatal(err)
	}
	if p := find(); *p.Color != "" || *p.PrintColor != "#112233" {
		t.Errorf("not removed: %q %q", *p.Color, *p.PrintColor)
	}
	var bad ValidationError
	if err := save(str("red"), nil); !errors.As(err, &bad) {
		t.Errorf("want ValidationError, got %v", err)
	}
}

// The duet mark comes once from "Duett" in the title (demo: Shallow) and is then edited per cast.
func TestDuetFlag(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	shallow, err := s.GetSong(ctx, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(shallow.Casts) == 0 || !shallow.Casts[0].Duet {
		t.Fatalf("Shallow (Duett) not marked: %+v", shallow.Casts)
	}
	bv, _ := s.GetSong(ctx, 3)
	if bv.Casts[0].Duet {
		t.Fatal("Black Velvet marked as duet")
	}

	shallow.Casts[0].Duet = false
	if _, err := s.SaveSong(ctx, shallow, "test"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSong(ctx, 8); got.Casts[0].Duet {
		t.Fatal("duet mark not removed")
	}

	// A duet needs two singers.
	bv.Casts[0].Duet = true
	if _, err := s.SaveSong(ctx, bv, "test"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSong(ctx, 3); got.Casts[0].Duet {
		t.Fatal("solo cast saved as duet")
	}

	rep, err := LoadRepertoire(ctx, s.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range rep.Arrangements {
		if a.ID == 11 && !a.Casts[0].Duet {
			t.Fatalf("repertoire misses duet mark: %+v", a.Casts)
		}
	}
}

func TestParkExcludedLast(t *testing.T) {
	secs := []Section{{Kind: "set", Name: "Set 1"}, {Kind: "excluded", Name: "Heute nicht"}, {Kind: "reserve", Name: "Reserve"}, {Kind: "encore", Name: "Zugabe"}}
	ParkExcludedLast(secs)
	got := []string{}
	for _, s := range secs {
		got = append(got, s.Name)
	}
	if strings.Join(got, ",") != "Set 1,Reserve,Zugabe,Heute nicht" {
		t.Fatalf("order = %v", got)
	}
}

// "+ Song" with artist and title of an existing work adds an arrangement and must not clear the shared fields.
func TestNewArrangementKeepsWork(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	d, err := s.GetSong(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	d.Genre, d.Year, d.BPM, d.OriginalTitle, d.SongNotes, d.GemaRelevant, d.IsOwnWork = "Rock", 1989, 91, "Original", "Note", false, true
	if _, err := s.SaveSong(ctx, d, "test"); err != nil {
		t.Fatal(err)
	}
	add := func(variant string, bpm float64) {
		t.Helper()
		if _, err := s.SaveSong(ctx, &SongDetail{Artist: d.Artist, SongTitle: d.SongTitle, Variant: variant, Kind: "song",
			BPM: bpm, Active: true, GemaRelevant: true}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	add("Eins", 0)
	got, _ := s.GetSong(ctx, 3)
	if got.Genre != "Rock" || got.Year != 1989 || got.BPM != 91 || got.OriginalTitle != "Original" || got.SongNotes != "Note" || got.GemaRelevant || !got.IsOwnWork {
		t.Fatalf("work changed: %+v", got)
	}
	add("Zwei", 95) // what was entered wins
	if got, _ = s.GetSong(ctx, 3); got.BPM != 95 || got.Genre != "Rock" {
		t.Fatalf("entered tempo not taken: %+v", got)
	}
}

// A form opened earlier must not overwrite the work changed through another arrangement, also within the same second.
func TestSongConflictThroughSibling(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	first, err := s.GetSong(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.SaveSong(ctx, &SongDetail{SongID: first.SongID, Artist: first.Artist, SongTitle: first.SongTitle, Variant: "Eins",
		Kind: first.Kind, Genre: first.Genre, BPM: first.BPM, Active: true, GemaRelevant: true}, "test")
	if err != nil {
		t.Fatal(err)
	}
	stale, _ := s.GetSong(ctx, 3)
	sibling, _ := s.GetSong(ctx, id)
	sibling.BPM = 99
	if _, err := s.SaveSong(ctx, sibling, "test"); err != nil {
		t.Fatal(err)
	}
	stale.Comment = "x"
	if _, err := s.SaveSong(ctx, stale, "test"); !errors.Is(err, ErrSongConflict) {
		t.Fatalf("want conflict through the sibling, got %v", err)
	}
	// Same arrangement, saved twice within one second.
	same, _ := s.GetSong(ctx, 3)
	other, _ := s.GetSong(ctx, 3)
	same.Comment = "one"
	if _, err := s.SaveSong(ctx, same, "test"); err != nil {
		t.Fatal(err)
	}
	other.Comment = "two"
	if _, err := s.SaveSong(ctx, other, "test"); !errors.Is(err, ErrSongConflict) {
		t.Fatalf("want conflict within the same second, got %v", err)
	}
	// Loading again is enough to save.
	other, _ = s.GetSong(ctx, 3)
	if other.BPM != 99 || other.Comment != "one" {
		t.Fatalf("unexpected %+v", other)
	}
	if _, err := s.SaveSong(ctx, other, "test"); err != nil {
		t.Fatal(err)
	}
}

func TestRepertoireGemaFields(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	d, _ := s.GetSong(ctx, 3)
	d.OriginalTitle, d.GemaRelevant = "Original", false
	if _, err := s.SaveSong(ctx, d, "test"); err != nil {
		t.Fatal(err)
	}
	rep, err := LoadRepertoire(ctx, s.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range rep.Arrangements {
		if a.ID == 3 && (a.OriginalTitle != "Original" || a.GemaRelevant) || a.ID == 4 && !a.GemaRelevant {
			t.Errorf("%s: original title %q, relevant %v", a.Title, a.OriginalTitle, a.GemaRelevant)
		}
	}
}

func mustExec(t *testing.T, s *Store, queries ...string) {
	t.Helper()
	for _, q := range queries {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
}

// Members can only be deleted while nothing refers to them.
func TestDeleteMember(t *testing.T) {
	ctx := context.Background()
	setup := []string{`INSERT INTO person(id, name, is_member) VALUES (8, 'Kim', 1)`, `INSERT INTO gig(id, date) VALUES (900, '2020-12-24')`}
	for name, use := range map[string]string{
		"singer":    `INSERT INTO arrangement_cast_singer(cast_id, person_id, position) VALUES (1, 8, 9)`,
		"readiness": `INSERT INTO arrangement_readiness(arrangement_id, person_id, readiness) VALUES (1, 8, 'no')`,
		"absent":    `INSERT INTO gig_participant(gig_id, person_id, attendance) VALUES (900, 8, 'absent')`,
		"replaced":  `INSERT INTO gig_participant(gig_id, person_id, is_substitute, replaces_person_id) VALUES (900, 5, 1, 8)`,
		"lyrics":    `INSERT INTO lyrics(title, content_html) VALUES ('L', '<p><span data-voice="p8">la</span></p>')`,
	} {
		s := NewStore(openDemo(t))
		mustExec(t, s, append(setup, use)...)
		var ve ValidationError
		if err := s.DeletePerson(ctx, 8, "test"); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}

	s := NewStore(openDemo(t))
	mustExec(t, s, append(setup, `INSERT INTO lyrics(title, content_html) VALUES ('L', '<span data-voice="p88">la</span>')`)...)
	list, err := s.ListPersons(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if want := !p.IsMember || p.ID == 8; p.Deletable != want {
			t.Errorf("deletable: %+v", p)
		}
	}
	if err := s.DeletePerson(ctx, 8, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePerson(ctx, 8, "test"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if id, err := s.SavePerson(ctx, &PersonDetail{Name: "New"}, "test"); err != nil || id != 9 {
		t.Fatalf("the id of a deleted person must not be used again: %d %v", id, err)
	}
}

func TestDeleteSubstitute(t *testing.T) {
	ctx := context.Background()
	today := time.Now()
	for _, x := range []struct {
		name, date, state string
		blocked           bool
	}{
		{"today", today.Format(time.DateOnly), "confirmed", true},
		{"next week", today.AddDate(0, 0, 7).Format(time.DateOnly), "inquiry", true},
		{"no date", "", "inquiry", true},
		{"cancelled", today.AddDate(0, 0, 7).Format(time.DateOnly), "cancelled", false},
		{"cancelled by the band", today.AddDate(0, 0, 7).Format(time.DateOnly), "cancelled_band", false},
		{"past", today.AddDate(0, 0, -7).Format(time.DateOnly), "confirmed", false},
	} {
		s := NewStore(openDemo(t))
		mustExec(t, s, `INSERT INTO gig(id, date, state, title) VALUES (900, '`+x.date+`', '`+x.state+`', 'Party')`,
			`INSERT INTO setlist(id, gig_id, name) VALUES (900, 900, 'S')`,
			`INSERT INTO gig_participant(gig_id, person_id, is_substitute, role, replaces_person_id) VALUES (900, 5, 1, 'vocal', 1)`)
		err := s.DeletePerson(ctx, 5, "test")
		var ve ValidationError
		if x.blocked != errors.As(err, &ve) || (!x.blocked && err != nil) {
			t.Errorf("%s: %v", x.name, err)
		}
		sl, err := s.Get(ctx, 900)
		if err != nil {
			t.Fatal(err)
		}
		if x.blocked != (len(sl.Substitutes) == 1) || x.blocked != (sl.Version == 1) {
			t.Errorf("%s: %+v", x.name, sl)
		}
	}

	// Song 3: Paula sings along in the first cast and alone in the second one, which is pinned.
	s := NewStore(openDemo(t))
	d, err := s.GetSong(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	d.Casts = []Cast{{Mode: "persons", Singers: []int64{5, 1}, Duet: true}, {Mode: "persons", Singers: []int64{5}}, {Mode: "all"}}
	if _, err := s.SaveSong(ctx, d, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePerson(ctx, 5, "test"); err != nil {
		t.Fatal(err)
	}
	d, err = s.GetSong(ctx, 3)
	if err != nil || len(d.Casts) != 2 || !slices.Equal(d.Casts[0].Singers, []int64{1}) || d.Casts[0].Duet || d.Casts[1].Mode != "all" || d.Casts[1].Priority != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	if len(d.Readiness) > 0 && d.Readiness["5"] != "" {
		t.Fatalf("%+v", d.Readiness)
	}
}

// Several lyrics per song: every cast chooses one, a single one applies to all casts.
func TestLyricsPerCast(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	if _, err := s.db.Exec(`INSERT INTO lyrics(id, title, content_html) VALUES (900, 'Solo', ''), (901, 'Duet', ''), (902, 'Other', '')`); err != nil {
		t.Fatal(err)
	}
	save := func(fn func(d *SongDetail)) *SongDetail {
		t.Helper()
		d, err := s.GetSong(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		fn(d)
		if _, err := s.SaveSong(ctx, d, "t"); err != nil {
			t.Fatal(err)
		}
		if d, err = s.GetSong(ctx, 3); err != nil {
			t.Fatal(err)
		}
		return d
	}
	// stage returns the text on stage per cast.
	stage := func() (files []string) {
		t.Helper()
		rep, err := LoadRepertoire(ctx, s.db)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := s.GetSong(ctx, 3)
		sec := Section{Kind: "set", Name: "Set 1"}
		for _, c := range d.Casts {
			sec.Entries = append(sec.Entries, Entry{ArrangementID: 3, CastID: &c.ID, SkipChange: true})
		}
		for _, e := range StageSetlist(&Setlist{Sections: []Section{sec}}, rep) {
			if !e.IsHeader {
				files = append(files, e.LyricsFileName)
			}
		}
		return files
	}
	d := save(func(d *SongDetail) { d.LyricsTexts = []LyricsRef{{ID: 900}} })
	if len(d.Casts) != 2 {
		t.Fatalf("casts: %+v", d.Casts)
	}
	if got := stage(); !slices.Equal(got, []string{"Solo", "Solo"}) {
		t.Errorf("one text: %v", got)
	}
	// Not chosen yet: the first one stays.
	save(func(d *SongDetail) { d.LyricsTexts = append(d.LyricsTexts, LyricsRef{ID: 901}) })
	if got := stage(); !slices.Equal(got, []string{"Solo", "Solo"}) {
		t.Errorf("not chosen: %v", got)
	}
	d = save(func(d *SongDetail) { d.Casts[0].LyricsID, d.Casts[1].LyricsID = 900, 901 })
	if got := stage(); !slices.Equal(got, []string{"Solo", "Duet"}) {
		t.Errorf("chosen: %v", got)
	}
	// Without the field (nil) the lyrics stay; lyrics of another song cannot be chosen.
	d = save(func(d *SongDetail) { d.LyricsTexts, d.Casts[0].LyricsID = nil, 902 })
	if len(d.LyricsTexts) != 2 || d.Casts[0].LyricsID != 0 || d.Casts[1].LyricsID != 901 {
		t.Errorf("%+v", d)
	}
	// Removing a text takes the choice with it.
	d = save(func(d *SongDetail) { d.LyricsTexts = d.LyricsTexts[:1] })
	if got := stage(); !slices.Equal(got, []string{"Solo", "Solo"}) || d.Casts[1].LyricsID != 0 {
		t.Errorf("removed: %v %+v", got, d.Casts)
	}
	// A form opened before somebody assigned other lyrics is refused.
	if _, err := s.db.Exec(`INSERT INTO arrangement_lyrics VALUES (3, 902, 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSong(ctx, d, "t"); !errors.Is(err, ErrSongConflict) {
		t.Errorf("stale form: %v", err)
	}
	if _, err := s.SaveSong(ctx, &SongDetail{SongTitle: "New", LyricsTexts: []LyricsRef{{ID: 999, Title: "Gone"}}}, "t"); err == nil {
		t.Error("unknown lyrics accepted")
	}
}
