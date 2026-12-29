// Package editor holds the setlist editor: repertoire for the song search, gigs with their
// setlists in SQLite, and the conversion of an edited setlist for the stage view.
package editor

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/keys"
)

// Person is a band member or a substitute.
type Person struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	IsMember bool     `json:"isMember"`
	IsSinger bool     `json:"isSinger"` // sings in at least one cast
	Roles    []string `json:"roles"`
}

// Cast is one singer variant of an arrangement ("1. Sänger", "2. Sänger").
type Cast struct {
	ID       int64  `json:"id"`
	Priority int    `json:"priority"`
	Mode     string `json:"mode"` // persons, all, unknown, none
	// Singers in voice order: first = voice 1 (lyrics white), second = voice 2/background (cyan).
	Singers   []int64 `json:"singers"`
	Pitch     string  `json:"pitch"`
	Guitar    string  `json:"guitar"`
	Key       string  `json:"key"`
	Bass      string  `json:"bass"`
	StartNote string  `json:"startNote"`
	// Duet: every singer counts 1/n in the songs-per-singer figure; otherwise only voice 1 counts.
	Duet bool `json:"duet"`
	// LyricsID chooses among several lyrics of the arrangement, 0 = not chosen. With a single text it does not matter.
	LyricsID int64 `json:"lyricsId"`
	// Sheet is the sheet of the arrangement that fits this key best (read-only), nil = no sheets.
	Sheet *CastSheet `json:"sheet,omitempty"`
}

// SheetRef is a sheet of the keyboarder (#/sheets/<id>) with the key it is written in ("" = not set).
type SheetRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Key   string `json:"key"`
	White bool   `json:"white,omitempty"` // shown on a white background
}

// LyricsRef is a text of an arrangement (#/lyrics/<id>).
type LyricsRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// loadLyricsRefs returns the lyrics per arrangement, the first one first (all arrangements if id is 0).
func loadLyricsRefs(ctx context.Context, db *sql.DB, id int64) (map[int64][]LyricsRef, error) {
	out := map[int64][]LyricsRef{}
	err := eachRow(ctx, db, `
		SELECT x.arrangement_id, l.id, l.title FROM arrangement_lyrics x JOIN lyrics l ON l.id = x.lyrics_id
		WHERE ? = 0 OR x.arrangement_id = ? ORDER BY x.position, l.id`, []any{id, id}, func(rows *sql.Rows) error {
		var arrID int64
		var l LyricsRef
		err := rows.Scan(&arrID, &l.ID, &l.Title)
		out[arrID] = append(out[arrID], l)
		return err
	})
	return out, err
}

// LyricsFor is the title of the text these singers use: the one chosen for them, otherwise the first.
// The same rule is implemented in ui/js/editor-core.js (lyricsFor).
func (a *Arrangement) LyricsFor(c *Cast) string {
	if c != nil {
		for _, l := range a.LyricsTexts {
			if l.ID == c.LyricsID {
				return l.Title
			}
		}
	}
	return a.Lyrics
}

// CastSheet is a sheet as used for a cast.
type CastSheet struct {
	SheetRef
	// Transpose is the number of semitones to set on the keyboard, nil = unknown (a key is missing).
	Transpose *int `json:"transpose"`
}

// pickSheet chooses the sheet for the key a song is played in: the one with the least transposing,
// otherwise (no key to compare) the first one.
func pickSheet(sheets []SheetRef, played string) *CastSheet {
	var best *CastSheet
	abs := func(n int) int { return max(n, -n) }
	for _, s := range sheets {
		x := &CastSheet{SheetRef: s}
		if n, ok := keys.Transpose(s.Key, played); ok {
			x.Transpose = &n
		}
		if best == nil || x.Transpose != nil && (best.Transpose == nil || abs(*x.Transpose) < abs(*best.Transpose)) {
			best = x
		}
	}
	return best
}

// loadSheetRefs returns the sheets per arrangement (all arrangements if id is 0).
func loadSheetRefs(ctx context.Context, db *sql.DB, id int64) (map[int64][]SheetRef, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT x.arrangement_id, s.id, s.title, COALESCE(s.song_key, ''), s.is_white
		FROM arrangement_sheet x JOIN sheet s ON s.id = x.sheet_id
		WHERE ? = 0 OR x.arrangement_id = ? ORDER BY s.title COLLATE NOCASE`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]SheetRef{}
	for rows.Next() {
		var arrID int64
		var s SheetRef
		if err := rows.Scan(&arrID, &s.ID, &s.Title, &s.Key, &s.White); err != nil {
			return nil, err
		}
		out[arrID] = append(out[arrID], s)
	}
	return out, rows.Err()
}

// Arrangement is one row of the old Songbase, the unit that goes into a setlist.
type Arrangement struct {
	ID          int64             `json:"id"`
	SongID      int64             `json:"songId"`
	Title       string            `json:"title"` // stage title, e.g. "Angels (L)"
	Artist      string            `json:"artist"`
	SongTitle   string            `json:"songTitle"`
	Kind        string            `json:"kind"` // song, medley, filler, pause
	Variant     string            `json:"variant"`
	Genre       string            `json:"genre"`
	BPM         float64           `json:"bpm"`
	Year        int               `json:"year"`
	DurationSec int               `json:"durationSec"`
	Solos       string            `json:"solos"`
	Comment     string            `json:"comment"`
	StartBy     string            `json:"startBy"`     // who counts in
	StageLight  string            `json:"stageLight"`  // notes for the light technician
	Lyrics      string            `json:"lyrics"`      // title of the first text, or lyrics file name without .docx
	LyricsID    int64             `json:"lyricsId"`    // first text in the lyrics editor (#/lyrics/<id>), 0 = none
	LyricsTexts []LyricsRef       `json:"lyricsTexts"` // all texts; Cast.LyricsID chooses if there are several
	Sheets      []SheetRef        `json:"sheets"`      // sheets for the keyboarder, one per key
	Audio       string            `json:"audio"`       // MP3 name or path in Nextcloud
	AudioLinked bool              `json:"audioLinked"`
	AudioID     int64             `json:"audioId,omitempty"`      // linked file (/api/media/<id>), 0 = none
	AudioSize   int64             `json:"audioSize,omitempty"`    // bytes, for "Offline speichern"
	AudioVer    string            `json:"audioVersion,omitempty"` // changes when the file changes
	Recordings  []Recording       `json:"recordings,omitempty"`   // all recordings, the default one (Audio) among them
	Active      bool              `json:"active"`
	AcousticOK  bool              `json:"acousticOk"` // can be played on the acoustic set
	Casts       []Cast            `json:"casts"`
	Readiness   map[string]string `json:"readiness"` // person id -> yes, no, prep, partial

	// For the GEMA list: title of the work if it differs, and whether the work belongs on the list.
	OriginalTitle string `json:"originalTitle,omitempty"`
	GemaRelevant  bool   `json:"gemaRelevant"`
}

// Repertoire is everything the editor needs for search, variant choice and checks.
// About 250 arrangements, small enough to send at once and search in the browser.
type Repertoire struct {
	Persons      []Person      `json:"persons"`
	Arrangements []Arrangement `json:"arrangements"`
	Transitions  [][2]int64    `json:"transitions"` // from arrangement id -> to arrangement id
}

// LoadRepertoire reads the repertoire from the database.
func LoadRepertoire(ctx context.Context, db *sql.DB) (*Repertoire, error) {
	rep := &Repertoire{Persons: []Person{}, Arrangements: []Arrangement{}, Transitions: [][2]int64{}}

	persons := map[int64]*Person{}
	rows, err := db.QueryContext(ctx, `
		SELECT p.id, p.name, p.is_member,
		       EXISTS (SELECT 1 FROM arrangement_cast_singer s WHERE s.person_id = p.id),
		       COALESCE((SELECT group_concat(role) FROM person_role r WHERE r.person_id = p.id), '')
		FROM person p WHERE p.is_active = 1 ORDER BY p.is_member DESC, p.name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p Person
		var roles string
		if err := rows.Scan(&p.ID, &p.Name, &p.IsMember, &p.IsSinger, &roles); err != nil {
			rows.Close()
			return nil, err
		}
		p.Roles = splitList(roles)
		rep.Persons = append(rep.Persons, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range rep.Persons {
		persons[rep.Persons[i].ID] = &rep.Persons[i]
	}

	sheets, err := loadSheetRefs(ctx, db, 0)
	if err != nil {
		return nil, err
	}

	texts, err := loadLyricsRefs(ctx, db, 0)
	if err != nil {
		return nil, err
	}

	recordings, err := loadRecordings(ctx, db)
	if err != nil {
		return nil, err
	}

	index := map[int64]int{}
	rows, err = db.QueryContext(ctx, `
		SELECT a.id, a.song_id, a.stage_title, COALESCE(s.artist, ''), s.title, s.kind,
		       COALESCE(a.variant_label, ''), COALESCE(s.genre, ''), COALESCE(s.bpm, 0), COALESCE(s.year, 0),
		       COALESCE(a.duration_sec, 0), COALESCE(a.solos_info, ''), COALESCE(a.comment, ''),
		       COALESCE(a.start_by, ''), COALESCE(a.stage_light, ''),
		       COALESCE(l.title, m.legacy_ref, ''),
		       COALESCE(l.id, (SELECT t.id FROM lyrics t WHERE t.title = replace(m.legacy_ref, '.docx', '') COLLATE NOCASE ORDER BY t.id LIMIT 1), 0),
		       a.is_active, a.is_acoustic_ok,
		       COALESCE(au.source_path, au.legacy_ref, ''), COALESCE(au.status = 'linked', 0),
		       CASE WHEN au.status = 'linked' THEN au.id ELSE 0 END, COALESCE(au.size_bytes, 0), COALESCE(au.etag, ''),
		       COALESCE(s.original_title, ''), s.gema_relevant
		FROM arrangement a
		JOIN song s ON s.id = a.song_id
		LEFT JOIN media_file m ON m.id = a.lyrics_file_id
		LEFT JOIN lyrics l ON l.id = (SELECT lyrics_id FROM arrangement_lyrics WHERE arrangement_id = a.id ORDER BY position, lyrics_id LIMIT 1)
		LEFT JOIN media_file au ON au.id = a.audio_file_id
		ORDER BY a.stage_title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a Arrangement
		if err := rows.Scan(&a.ID, &a.SongID, &a.Title, &a.Artist, &a.SongTitle, &a.Kind, &a.Variant, &a.Genre,
			&a.BPM, &a.Year, &a.DurationSec, &a.Solos, &a.Comment, &a.StartBy, &a.StageLight, &a.Lyrics, &a.LyricsID, &a.Active, &a.AcousticOK, &a.Audio, &a.AudioLinked,
			&a.AudioID, &a.AudioSize, &a.AudioVer, &a.OriginalTitle, &a.GemaRelevant); err != nil {
			rows.Close()
			return nil, err
		}
		a.Lyrics = strings.TrimSuffix(a.Lyrics, ".docx")
		a.Casts = []Cast{}
		a.Sheets = append([]SheetRef{}, sheets[a.ID]...)
		a.LyricsTexts = append([]LyricsRef{}, texts[a.ID]...)
		a.Recordings = recordings[a.ID]
		a.Readiness = map[string]string{}
		index[a.ID] = len(rep.Arrangements)
		rep.Arrangements = append(rep.Arrangements, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = db.QueryContext(ctx, `
		SELECT c.id, c.arrangement_id, c.priority, c.singer_mode,
		       COALESCE(c.pitch_shift, ''), COALESCE(c.guitar_tuning, ''), COALESCE(c.song_key, ''),
		       COALESCE(c.bass_tuning, ''), COALESCE(c.start_note, ''), c.is_duet, COALESCE(c.lyrics_id, 0),
		       COALESCE((SELECT group_concat(person_id) FROM
		           (SELECT person_id FROM arrangement_cast_singer WHERE cast_id = c.id ORDER BY position)), '')
		FROM arrangement_cast c ORDER BY c.arrangement_id, c.priority`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Cast
		var arrID int64
		var singers string
		if err := rows.Scan(&c.ID, &arrID, &c.Priority, &c.Mode, &c.Pitch, &c.Guitar, &c.Key, &c.Bass, &c.StartNote, &c.Duet, &c.LyricsID, &singers); err != nil {
			rows.Close()
			return nil, err
		}
		c.Singers = []int64{}
		for _, s := range splitList(singers) {
			if id, err := strconv.ParseInt(s, 10, 64); err == nil {
				c.Singers = append(c.Singers, id)
			}
		}
		if i, ok := index[arrID]; ok {
			c.Sheet = pickSheet(rep.Arrangements[i].Sheets, c.Key)
			rep.Arrangements[i].Casts = append(rep.Arrangements[i].Casts, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = db.QueryContext(ctx, `SELECT arrangement_id, person_id, readiness FROM arrangement_readiness`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var arrID, personID int64
		var r string
		if err := rows.Scan(&arrID, &personID, &r); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := index[arrID]; ok {
			rep.Arrangements[i].Readiness[strconv.FormatInt(personID, 10)] = r
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = db.QueryContext(ctx, `SELECT from_arrangement_id, to_arrangement_id FROM transition`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t [2]int64
		if err := rows.Scan(&t[0], &t[1]); err != nil {
			return nil, err
		}
		rep.Transitions = append(rep.Transitions, t)
	}
	return rep, rows.Err()
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
