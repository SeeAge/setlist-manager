package editor

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/recording"
)

// Songbase: view and edit the repertoire (song = work, arrangement = one row of the old Songbase sheet).

// ErrSongNotFound is returned for unknown arrangement ids. errors.Is(err, ErrNotFound) holds.
var ErrSongNotFound error = msg.New("song not found").Of(ErrNotFound)

// ErrPersonNotFound is returned for unknown person ids. errors.Is(err, ErrNotFound) holds.
var ErrPersonNotFound error = msg.New("person not found").Of(ErrNotFound)

// ErrSongConflict is returned when someone else saved the song in the meantime.
var ErrSongConflict = msg.New("someone else has changed the song in the meantime")

var (
	songKinds      = map[string]bool{"song": true, "medley": true, "filler": true, "pause": true}
	castModes      = map[string]bool{"persons": true, "all": true, "unknown": true, "none": true}
	readinessKinds = map[string]bool{"yes": true, "no": true, "prep": true, "partial": true}
	personRoles    = map[string]bool{"vocal_m": true, "vocal_f": true, "guitar": true, "bass": true, "keys": true, "drums": true, "other": true}
	acousticRe     = regexp.MustCompile(`(?i)akustik`)
)

// SongRef names another arrangement (sibling variant of the same work).
type SongRef struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
}

// SetlistRef names a setlist that contains the song.
type SetlistRef struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Date     string   `json:"date"`     // of the gig, "" = none
	Sections []string `json:"sections"` // where the song stands, in order: "Set 1", "Reserve"
}

// SongDetail is one arrangement with its work, as the Songbase editor loads and saves it.
// Fields marked read-only are filled when loading and ignored when saving.
type SongDetail struct {
	ID     int64 `json:"id"`     // arrangement id, 0 = new
	SongID int64 `json:"songId"` // work; 0 = new work, or the existing one with the same artist and title

	// Work, shared by all arrangements of the song.
	Artist        string  `json:"artist"`
	SongTitle     string  `json:"songTitle"`
	Kind          string  `json:"kind"`
	Genre         string  `json:"genre"`
	Year          int     `json:"year"`
	BPM           float64 `json:"bpm"`
	OriginalTitle string  `json:"originalTitle"` // GEMA, when the stage title differs
	GemaRelevant  bool    `json:"gemaRelevant"`
	IsOwnWork     bool    `json:"isOwnWork"`
	SongNotes     string  `json:"songNotes"`

	// Arrangement (one row of the old sheet).
	Title       string `json:"title"` // read-only: stage title from SongTitle and Variant, unique ("Angels (L)")
	Variant     string `json:"variant"`
	DurationSec int    `json:"durationSec"`
	Solos       string `json:"solos"`
	StageLight  string `json:"stageLight"`
	StartBy     string `json:"startBy"`
	Comment     string `json:"comment"`
	AcousticOK  bool   `json:"acousticOk"`
	Active      bool   `json:"active"`
	Lyrics      string `json:"lyrics"` // lyrics file name without .docx
	Audio       string `json:"audio"`  // MP3 name or path in Nextcloud

	// LyricsTexts are the lyrics in the app, the first one applies until a cast has chosen; nil on saving = unchanged.
	LyricsTexts []LyricsRef `json:"lyricsTexts"`

	Casts         []Cast            `json:"casts"`
	Readiness     map[string]string `json:"readiness"`     // substitute person id -> yes, no, prep, partial
	TransitionsTo []int64           `json:"transitionsTo"` // always followed by these arrangements

	AudioLinked bool         `json:"audioLinked"` // read-only: file found in Nextcloud
	AudioID     int64        `json:"audioId"`     // read-only: linked file (/api/media/<id>), 0 = none
	Original    *Recording   `json:"original"`    // read-only: the original among the recordings (edited under #/audio), nil = none
	Sheets      []SheetRef   `json:"sheets"`      // read-only: sheets for the keyboarder (edited under #/sheets)
	Siblings    []SongRef    `json:"siblings"`    // read-only: other arrangements of the work
	UsedIn      int          `json:"usedIn"`      // read-only: number of setlists with this arrangement
	Setlists    []SetlistRef `json:"setlists"`    // read-only: these setlists, newest gig first
	UpdatedAt   string       `json:"updatedAt"`   // state as loaded (songRevision), must match when saving (concurrent edits)
}

// GetSong loads one arrangement for the Songbase editor.
func (s *Store) GetSong(ctx context.Context, id int64) (*SongDetail, error) {
	d := &SongDetail{ID: id, Casts: []Cast{}, Readiness: map[string]string{}, TransitionsTo: []int64{}, Siblings: []SongRef{}, Setlists: []SetlistRef{}}
	var audioPath, audioRef, audioStatus string
	var audioID int64
	// Before the values: if somebody saves in between, the form is refused later instead of overwriting that.
	revision, err := songRevision(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	d.UpdatedAt = revision
	err = s.db.QueryRowContext(ctx, `
		SELECT a.song_id, COALESCE(s.artist, ''), s.title, s.kind, COALESCE(s.genre, ''), COALESCE(s.year, 0),
		       COALESCE(s.bpm, 0), COALESCE(s.original_title, ''), s.gema_relevant, s.is_own_work, COALESCE(s.notes, ''),
		       a.stage_title, COALESCE(a.variant_label, ''), COALESCE(a.duration_sec, 0), COALESCE(a.solos_info, ''),
		       COALESCE(a.stage_light, ''), COALESCE(a.start_by, ''), COALESCE(a.comment, ''), a.is_acoustic_ok, a.is_active,
		       COALESCE(l.legacy_ref, ''), COALESCE(m.source_path, ''), COALESCE(m.legacy_ref, ''), COALESCE(m.status, ''), COALESCE(m.id, 0)
		FROM arrangement a JOIN song s ON s.id = a.song_id
		LEFT JOIN media_file l ON l.id = a.lyrics_file_id
		LEFT JOIN media_file m ON m.id = a.audio_file_id
		WHERE a.id = ?`, id).Scan(
		&d.SongID, &d.Artist, &d.SongTitle, &d.Kind, &d.Genre, &d.Year, &d.BPM, &d.OriginalTitle, &d.GemaRelevant, &d.IsOwnWork,
		&d.SongNotes, &d.Title, &d.Variant, &d.DurationSec, &d.Solos, &d.StageLight, &d.StartBy, &d.Comment, &d.AcousticOK,
		&d.Active, &d.Lyrics, &audioPath, &audioRef, &audioStatus, &audioID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSongNotFound
	}
	if err != nil {
		return nil, err
	}
	sheets, err := loadSheetRefs(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	d.Sheets = append([]SheetRef{}, sheets[id]...)
	texts, err := loadLyricsRefs(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	d.LyricsTexts = append([]LyricsRef{}, texts[id]...)
	d.Lyrics = strings.TrimSuffix(d.Lyrics, ".docx")
	d.Audio = audioRef
	if audioPath != "" {
		d.Audio = audioPath
	}
	d.AudioLinked = audioStatus == "linked"
	if d.AudioLinked {
		d.AudioID = audioID
	}

	recs, err := loadRecordings(ctx, s.db)
	if err != nil {
		return nil, err
	}
	for i, r := range recs[id] {
		if r.Kind == recording.Original && (d.Original == nil || r.Default) {
			d.Original = &recs[id][i]
		}
	}

	casts, err := loadCasts(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	d.Casts = append(d.Casts, casts...)

	if err := eachRow(ctx, s.db, `SELECT person_id, readiness FROM arrangement_readiness WHERE arrangement_id = ?`, []any{id},
		func(rows *sql.Rows) error {
			var pid int64
			var r string
			if err := rows.Scan(&pid, &r); err != nil {
				return err
			}
			d.Readiness[strconv.FormatInt(pid, 10)] = r
			return nil
		}); err != nil {
		return nil, err
	}
	if err := eachRow(ctx, s.db, `SELECT to_arrangement_id FROM transition WHERE from_arrangement_id = ? ORDER BY rowid`, []any{id},
		func(rows *sql.Rows) error {
			var to int64
			if err := rows.Scan(&to); err != nil {
				return err
			}
			d.TransitionsTo = append(d.TransitionsTo, to)
			return nil
		}); err != nil {
		return nil, err
	}
	err = eachRow(ctx, s.db, `SELECT id, stage_title, is_active FROM arrangement WHERE song_id = ? AND id <> ? ORDER BY stage_title COLLATE NOCASE`,
		[]any{d.SongID, id}, func(rows *sql.Rows) error {
			var r SongRef
			if err := rows.Scan(&r.ID, &r.Title, &r.Active); err != nil {
				return err
			}
			d.Siblings = append(d.Siblings, r)
			return nil
		})
	if err != nil {
		return nil, err
	}
	if d.Setlists, err = s.loadSetlistRefs(ctx, id); err != nil {
		return nil, err
	}
	d.UsedIn = len(d.Setlists)
	return d, nil
}

// loadSetlistRefs returns the setlists with the arrangement in the order of List, each once.
func (s *Store) loadSetlistRefs(ctx context.Context, arrangementID int64) ([]SetlistRef, error) {
	list := []SetlistRef{}
	err := eachRow(ctx, s.db, `
		SELECT DISTINCT sl.id, COALESCE(g.date, ''), COALESCE(g.title, ''), COALESCE(g.venue_name, ''), sec.name, sec.position
		FROM setlist_entry e JOIN setlist_section sec ON sec.id = e.section_id
		JOIN setlist sl ON sl.id = sec.setlist_id LEFT JOIN gig g ON g.id = sl.gig_id
		WHERE e.arrangement_id = ?
		ORDER BY g.date DESC, sl.id DESC, sec.position`, []any{arrangementID}, func(rows *sql.Rows) error {
		var r SetlistRef
		var title, venue, section string
		var position int
		if err := rows.Scan(&r.ID, &r.Date, &title, &venue, &section, &position); err != nil {
			return err
		}
		if len(list) == 0 || list[len(list)-1].ID != r.ID {
			r.Name = setlistName(s.bandName(), r.Date, title, venue)
			list = append(list, r)
		}
		last := &list[len(list)-1]
		last.Sections = append(last.Sections, section)
		return nil
	})
	return list, err
}

// songRevision identifies the state of an arrangement and its work, as far as the song form edits them. It covers the
// values themselves: changes to the work through another arrangement count, and so do two within the same second.
func songRevision(ctx context.Context, q queryer, id int64) (string, error) {
	h := sha256.New()
	// Sheets and recordings are edited elsewhere, and the MP3 scan replaces audio_file_id by itself.
	for _, query := range []string{
		`SELECT s.id, s.kind, s.artist, s.title, s.year, s.genre, s.bpm, s.original_title, s.is_own_work, s.gema_relevant, s.notes
			FROM song s JOIN arrangement a ON a.song_id = s.id WHERE a.id = ?`,
		`SELECT updated_at, stage_title, variant_label, duration_sec, solos_info, stage_light, start_by, comment, is_acoustic_ok, is_active
			FROM arrangement WHERE id = ?`,
		`SELECT id, priority, singer_mode, pitch_shift, guitar_tuning, song_key, bass_tuning, start_note, is_duet, lyrics_id
			FROM arrangement_cast WHERE arrangement_id = ? ORDER BY id`,
		`SELECT lyrics_id FROM arrangement_lyrics WHERE arrangement_id = ? ORDER BY position, lyrics_id`,
		`SELECT s.cast_id, s.person_id, s.position FROM arrangement_cast_singer s JOIN arrangement_cast c ON c.id = s.cast_id
			WHERE c.arrangement_id = ? ORDER BY s.cast_id, s.position`,
		`SELECT person_id, readiness FROM arrangement_readiness WHERE arrangement_id = ? ORDER BY person_id`,
		`SELECT to_arrangement_id FROM transition WHERE from_arrangement_id = ? ORDER BY to_arrangement_id`,
	} {
		fmt.Fprintln(h, "table")
		if err := eachRow(ctx, q, query, []any{id}, func(rows *sql.Rows) error {
			cols, err := rows.Columns()
			if err != nil {
				return err
			}
			row, ptrs := make([]any, len(cols)), make([]any, len(cols))
			for i := range row {
				ptrs[i] = &row[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return err
			}
			fmt.Fprintf(h, "%#v\n", row)
			return nil
		}); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

// keepWork fills what the form of a new song leaves open with the values of the existing work it joins, so that adding
// an arrangement does not clear genre, year or tempo of the others. Values that were entered win.
func keepWork(ctx context.Context, tx *sql.Tx, songID int64, d *SongDetail) error {
	var old SongDetail
	if err := tx.QueryRowContext(ctx, `SELECT kind, COALESCE(genre, ''), COALESCE(year, 0), COALESCE(bpm, 0),
		COALESCE(original_title, ''), is_own_work, gema_relevant, COALESCE(notes, '') FROM song WHERE id = ?`, songID).
		Scan(&old.Kind, &old.Genre, &old.Year, &old.BPM, &old.OriginalTitle, &old.IsOwnWork, &old.GemaRelevant, &old.SongNotes); err != nil {
		return err
	}
	d.Genre = cmp.Or(d.Genre, old.Genre)
	d.Year = cmp.Or(d.Year, old.Year)
	d.BPM = cmp.Or(d.BPM, old.BPM)
	d.OriginalTitle = cmp.Or(d.OriginalTitle, old.OriginalTitle)
	d.SongNotes = cmp.Or(d.SongNotes, old.SongNotes)
	// These always have a value; what an empty form starts with (songbase-core.js, emptySong) counts as left open.
	if d.Kind == "song" {
		d.Kind = old.Kind
	}
	d.IsOwnWork = d.IsOwnWork || old.IsOwnWork
	d.GemaRelevant = d.GemaRelevant && old.GemaRelevant
	return nil
}

// SaveSong creates (d.ID == 0) or updates an arrangement and its work. It returns the arrangement id.
func (s *Store) SaveSong(ctx context.Context, d *SongDetail, user string) (int64, error) {
	if err := normalizeSong(d); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	ts := now()
	var oldAudioID, oldLyricsID sql.NullInt64
	action := "create"
	if d.ID != 0 {
		action = "update"
		err := tx.QueryRowContext(ctx, `SELECT audio_file_id, lyrics_file_id FROM arrangement WHERE id = ?`, d.ID).
			Scan(&oldAudioID, &oldLyricsID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrSongNotFound
		}
		if err != nil {
			return 0, err
		}
		if d.UpdatedAt != "" {
			revision, err := songRevision(ctx, tx, d.ID)
			if err != nil {
				return 0, err
			}
			if d.UpdatedAt != revision {
				return 0, ErrSongConflict
			}
		}
	}

	// Work: the given one, else an existing one with the same artist and title, else a new one.
	songID := d.SongID
	if songID == 0 {
		err := tx.QueryRowContext(ctx, `SELECT id FROM song WHERE COALESCE(artist, '') = ? AND title = ?`, d.Artist, d.SongTitle).Scan(&songID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		if songID != 0 && d.ID == 0 {
			if err := keepWork(ctx, tx, songID, d); err != nil {
				return 0, err
			}
		}
	}
	var scope undoScope
	if d.ID != 0 {
		scope.arrangements = []int64{d.ID}
	}
	var renamed []sibling // the other arrangements, when the title of the work changes
	if songID != 0 {
		scope.songs = []int64{songID}
		if renamed, err = renamedSiblings(ctx, tx, songID, d); err != nil {
			return 0, err
		}
		for _, r := range renamed {
			scope.arrangements = append(scope.arrangements, r.id)
		}
	}
	rec, err := s.record(ctx, tx, user, scope)
	if err != nil {
		return 0, err
	}
	songArgs := []any{d.Kind, nullIfEmpty(d.Artist), d.SongTitle, nullIfZero(d.Year), nullIfEmpty(d.Genre), nullIfZeroF(d.BPM),
		nullIfEmpty(d.OriginalTitle), d.IsOwnWork, d.GemaRelevant, nullIfEmpty(d.SongNotes), ts}
	if songID == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO song(kind, artist, title, year, genre, bpm, original_title, is_own_work,
			gema_relevant, notes, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, songArgs...)
		if err != nil {
			return 0, uniqueErr(err, "there is already a song “{title}” by {artist}", "title", d.SongTitle, "artist", d.Artist)
		}
		songID, _ = res.LastInsertId()
		rec.scope.songs = append(rec.scope.songs, songID)
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE song SET kind=?, artist=?, title=?, year=?, genre=?, bpm=?, original_title=?,
			is_own_work=?, gema_relevant=?, notes=?, updated_at=? WHERE id=?`, append(songArgs, songID)...)
		if err != nil {
			return 0, uniqueErr(err, "there is already another song “{title}” by {artist}", "title", d.SongTitle, "artist", d.Artist)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, invalid("the song (work) no longer exists")
		}
	}

	for _, r := range renamed {
		title := stageTitle(d.SongTitle, r.variant)
		if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET stage_title = ?, updated_at = ? WHERE id = ?`, title, ts, r.id); err != nil {
			return 0, titleErr(err, title)
		}
		if err := logEntity(ctx, tx, "arrangement", r.id, "update", user, map[string]any{"title": title}); err != nil {
			return 0, err
		}
	}

	// Media: keep the existing link when the name did not change (it may already be linked to Nextcloud).
	audioID, err := mediaFor(ctx, tx, "audio", d.Audio, oldAudioID)
	if err != nil {
		return 0, err
	}
	lyricsID, err := mediaFor(ctx, tx, "lyrics", d.Lyrics, oldLyricsID)
	if err != nil {
		return 0, err
	}

	arrArgs := []any{songID, d.Title, nullIfEmpty(d.Variant), nullIfZero(d.DurationSec), nullIfEmpty(d.Solos), nullIfEmpty(d.StageLight),
		nullIfEmpty(d.StartBy), nullIfEmpty(d.Comment), d.AcousticOK, audioID, lyricsID, d.Active, ts}
	id := d.ID
	if id == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO arrangement(song_id, stage_title, variant_label, duration_sec, solos_info,
			stage_light, start_by, comment, is_acoustic_ok, audio_file_id, lyrics_file_id, is_active, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, arrArgs...)
		if err != nil {
			return 0, titleErr(err, d.Title)
		}
		id, _ = res.LastInsertId()
		rec.scope.arrangements = append(rec.scope.arrangements, id)
	} else {
		var oldSongID int64
		if err := tx.QueryRowContext(ctx, `SELECT song_id FROM arrangement WHERE id = ?`, id).Scan(&oldSongID); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET song_id=?, stage_title=?, variant_label=?, duration_sec=?, solos_info=?,
			stage_light=?, start_by=?, comment=?, is_acoustic_ok=?, audio_file_id=?, lyrics_file_id=?, is_active=?, updated_at=?
			WHERE id=?`, append(arrArgs, id)...); err != nil {
			return 0, titleErr(err, d.Title)
		}
		if oldSongID != songID {
			if err := deleteOrphanSong(ctx, tx, oldSongID); err != nil {
				return 0, err
			}
		}
	}

	if err := addDefaultRecording(ctx, tx, id); err != nil {
		return 0, err
	}
	if d.LyricsTexts != nil {
		if err := writeLyricsLinks(ctx, tx, id, d.LyricsTexts); err != nil {
			return 0, err
		}
	}
	if err := writeCasts(ctx, tx, id, d.Casts); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement_readiness WHERE arrangement_id = ?`, id); err != nil {
		return 0, err
	}
	for pid, r := range d.Readiness {
		n, _ := strconv.ParseInt(pid, 10, 64)
		if _, err := tx.ExecContext(ctx, `INSERT INTO arrangement_readiness(arrangement_id, person_id, readiness) VALUES (?,?,?)`, id, n, r); err != nil {
			return 0, foreignKey(err, "unknown substitute {person}", "person", pid)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM transition WHERE from_arrangement_id = ?`, id); err != nil {
		return 0, err
	}
	for _, to := range d.TransitionsTo {
		if to == id {
			return 0, invalid("a song cannot follow itself")
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO transition(from_arrangement_id, to_arrangement_id) VALUES (?,?)`, id, to); err != nil {
			return 0, foreignKey(err, "unknown following song")
		}
	}
	if err := logEntity(ctx, tx, "arrangement", id, action, user, map[string]any{"title": d.Title}); err != nil {
		return 0, err
	}
	return id, rec.commit(ctx)
}

// loadCasts returns the casts of an arrangement by priority.
func loadCasts(ctx context.Context, q queryer, arrangementID int64) ([]Cast, error) {
	var casts []Cast
	err := eachRow(ctx, q, `
		SELECT c.id, c.priority, c.singer_mode, COALESCE(c.pitch_shift, ''), COALESCE(c.guitar_tuning, ''),
		       COALESCE(c.song_key, ''), COALESCE(c.bass_tuning, ''), COALESCE(c.start_note, ''), c.is_duet, COALESCE(c.lyrics_id, 0),
		       COALESCE((SELECT group_concat(person_id) FROM
		           (SELECT person_id FROM arrangement_cast_singer WHERE cast_id = c.id ORDER BY position)), '')
		FROM arrangement_cast c WHERE c.arrangement_id = ? ORDER BY c.priority`, []any{arrangementID}, func(rows *sql.Rows) error {
		c := Cast{Singers: []int64{}}
		var singers string
		if err := rows.Scan(&c.ID, &c.Priority, &c.Mode, &c.Pitch, &c.Guitar, &c.Key, &c.Bass, &c.StartNote, &c.Duet, &c.LyricsID, &singers); err != nil {
			return err
		}
		for _, p := range splitList(singers) {
			if n, err := strconv.ParseInt(p, 10, 64); err == nil {
				c.Singers = append(c.Singers, n)
			}
		}
		casts = append(casts, c)
		return nil
	})
	return casts, err
}

// DeleteSong removes an arrangement that no setlist uses, and its work when no other arrangement is left.
func (s *Store) DeleteSong(ctx context.Context, id int64, user string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rec, err := s.record(ctx, tx, user, undoScope{arrangements: []int64{id}})
	if err != nil {
		return err
	}
	title, used, err := deleteSongTx(ctx, tx, id, user)
	if err != nil {
		return err
	}
	if used > 0 {
		return invalid("“{title}” is used in {n} setlist(s) and cannot be deleted. Set it to “no longer in the repertoire” instead.", "title", title, "n", used)
	}
	return rec.commit(ctx)
}

// stageTitle is the title of an arrangement in the repertoire and in setlists: "Angels", "Angels (L)".
// It always follows from the work title and the variant.
func stageTitle(songTitle, variant string) string {
	if variant == "" {
		return songTitle
	}
	return songTitle + " (" + variant + ")"
}

type sibling struct {
	id      int64
	variant string
}

// renamedSiblings returns the other arrangements of the work when saving d changes the title of the work.
func renamedSiblings(ctx context.Context, tx *sql.Tx, songID int64, d *SongDetail) ([]sibling, error) {
	var list []sibling
	err := eachRow(ctx, tx, `SELECT a.id, COALESCE(a.variant_label, '') FROM arrangement a JOIN song s ON s.id = a.song_id
		WHERE s.id = ? AND s.title <> ? AND a.id <> ? ORDER BY a.id`, []any{songID, d.SongTitle, d.ID},
		func(rows *sql.Rows) error {
			var r sibling
			err := rows.Scan(&r.id, &r.variant)
			list = append(list, r)
			return err
		})
	return list, err
}

func titleErr(err error, title string) error {
	return uniqueErr(err, "the title “{title}” already exists, please tell them apart by the variant", "title", title)
}

func normalizeSong(d *SongDetail) error {
	for _, p := range []*string{&d.Artist, &d.SongTitle, &d.Kind, &d.Genre, &d.OriginalTitle, &d.SongNotes, &d.Title, &d.Variant,
		&d.Solos, &d.StageLight, &d.StartBy, &d.Comment, &d.Lyrics, &d.Audio} {
		*p = strings.TrimSpace(*p)
	}
	d.Lyrics = strings.TrimSuffix(d.Lyrics, ".docx")
	if d.Kind == "" {
		d.Kind = "song"
	}
	if !songKinds[d.Kind] {
		return invalid("unknown type “{kind}”", "kind", d.Kind)
	}
	if d.SongTitle == "" {
		return invalid("the title is missing")
	}
	d.Title = stageTitle(d.SongTitle, d.Variant)
	if d.DurationSec < 0 || d.DurationSec > 4*3600 {
		return invalid("invalid length")
	}
	if d.Year != 0 && (d.Year < 1000 || d.Year > 9999) {
		return invalid("invalid year {year}", "year", d.Year)
	}
	if d.BPM < 0 || d.BPM > 400 {
		return invalid("invalid tempo")
	}
	if !d.AcousticOK && acousticRe.MatchString(d.Comment) {
		d.AcousticOK = true
	}
	for i := range d.Casts {
		c := &d.Casts[i]
		c.Priority = i + 1 // order in the list = 1., 2. singer
		if c.Mode == "" {
			c.Mode = "persons"
		}
		if !castModes[c.Mode] {
			return invalid("unknown kind of singers “{mode}”", "mode", c.Mode)
		}
		seen := map[int64]bool{}
		for _, p := range c.Singers {
			if seen[p] {
				return invalid("singer {n}: someone is entered twice", "n", c.Priority)
			}
			seen[p] = true
		}
		if c.Mode != "persons" {
			c.Singers = nil
		} else if len(c.Singers) == 0 {
			return invalid("singer {n}: please choose singers or set “All”, “?” or “no vocals”", "n", c.Priority)
		}
		for _, p := range []*string{&c.Pitch, &c.Guitar, &c.Key, &c.Bass, &c.StartNote} {
			*p = strings.TrimSpace(*p)
		}
	}
	for pid, r := range d.Readiness {
		if r == "" {
			delete(d.Readiness, pid)
			continue
		}
		if !readinessKinds[r] {
			return invalid("unknown answer “{value}” for a substitute", "value", r)
		}
		if _, err := strconv.ParseInt(pid, 10, 64); err != nil {
			return invalid("invalid person “{person}”", "person", pid)
		}
	}
	return nil
}

// writeLyricsLinks links the arrangement to exactly these lyrics, in this order.
func writeLyricsLinks(ctx context.Context, tx *sql.Tx, arrangementID int64, texts []LyricsRef) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement_lyrics WHERE arrangement_id = ?`, arrangementID); err != nil {
		return err
	}
	for i, l := range texts {
		if _, err := tx.ExecContext(ctx, `INSERT INTO arrangement_lyrics(arrangement_id, lyrics_id, position) VALUES (?,?,?)
			ON CONFLICT DO NOTHING`, arrangementID, l.ID, i+1); err != nil {
			return foreignKey(err, "the lyrics “{title}” no longer exist", "title", l.Title)
		}
	}
	return nil
}

// writeCasts updates the casts in place (setlists may pin a cast id) and replaces their singers.
func writeCasts(ctx context.Context, tx *sql.Tx, arrangementID int64, casts []Cast) error {
	existing := map[int64]bool{}
	err := eachRow(ctx, tx, `SELECT id FROM arrangement_cast WHERE arrangement_id = ?`, []any{arrangementID}, func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		existing[id] = true
		return nil
	})
	if err != nil {
		return err
	}
	// Free the priorities first, so that swapping 1. and 2. singer does not hit UNIQUE(arrangement_id, priority).
	if _, err := tx.ExecContext(ctx, `UPDATE arrangement_cast SET priority = -id WHERE arrangement_id = ?`, arrangementID); err != nil {
		return err
	}
	// Only one of the lyrics of the arrangement can be chosen.
	const chosenLyrics = `(SELECT lyrics_id FROM arrangement_lyrics WHERE lyrics_id = ? AND arrangement_id = ?)`
	keep := map[int64]bool{}
	for _, c := range casts {
		// A duet needs at least two singers.
		duet := c.Duet && c.Mode == "persons" && len(c.Singers) >= 2
		args := []any{c.Priority, c.Mode, nullIfEmpty(c.Pitch), nullIfEmpty(c.Guitar), nullIfEmpty(c.Key), nullIfEmpty(c.Bass), nullIfEmpty(c.StartNote), duet,
			c.LyricsID, arrangementID}
		id := c.ID
		if id != 0 && existing[id] {
			if _, err := tx.ExecContext(ctx, `UPDATE arrangement_cast SET priority=?, singer_mode=?, pitch_shift=?, guitar_tuning=?,
				song_key=?, bass_tuning=?, start_note=?, is_duet=?, lyrics_id=`+chosenLyrics+` WHERE id=?`, append(args, id)...); err != nil {
				return err
			}
		} else {
			res, err := tx.ExecContext(ctx, `INSERT INTO arrangement_cast(arrangement_id, priority, singer_mode, pitch_shift,
				guitar_tuning, song_key, bass_tuning, start_note, is_duet, lyrics_id) VALUES (?,?,?,?,?,?,?,?,?,`+chosenLyrics+`)`, append([]any{arrangementID}, args...)...)
			if err != nil {
				return err
			}
			id, _ = res.LastInsertId()
		}
		keep[id] = true
		if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement_cast_singer WHERE cast_id = ?`, id); err != nil {
			return err
		}
		for i, p := range c.Singers {
			if _, err := tx.ExecContext(ctx, `INSERT INTO arrangement_cast_singer(cast_id, person_id, position) VALUES (?,?,?)`, id, p, i+1); err != nil {
				return foreignKey(err, "unknown singer")
			}
		}
	}
	for id := range existing {
		if keep[id] {
			continue
		}
		// Setlists that pinned this cast fall back to the automatic choice.
		if _, err := tx.ExecContext(ctx, `UPDATE setlist_entry SET cast_id = NULL WHERE cast_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement_cast WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// mediaFor returns the media_file id for name: the old one if the name is unchanged, else an existing
// row with that name (as the Songbase import does), else a new one with status missing.
func mediaFor(ctx context.Context, tx *sql.Tx, kind, name string, old sql.NullInt64) (any, error) {
	if name == "" {
		return nil, nil
	}
	if old.Valid {
		var ref, path string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(legacy_ref, ''), COALESCE(source_path, '') FROM media_file WHERE id = ?`, old.Int64).
			Scan(&ref, &path); err == nil {
			if name == path || name == ref || name == strings.TrimSuffix(ref, ".docx") {
				return old.Int64, nil
			}
		}
	}
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM media_file WHERE kind = ? AND (legacy_ref = ? OR legacy_ref = ? OR source_path = ?)
		ORDER BY status = 'linked' DESC, id LIMIT 1`, kind, name, name+".docx", name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO media_file(kind, legacy_ref) VALUES (?, ?)`, kind, name)
	if err != nil {
		return nil, err
	}
	id, _ = res.LastInsertId()
	return id, nil
}

func deleteOrphanSong(ctx context.Context, tx *sql.Tx, songID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM song WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM arrangement WHERE song_id = ?)
		AND NOT EXISTS (SELECT 1 FROM medley_part WHERE part_song_id = ?)`, songID, songID, songID)
	return err
}

// ---------------------------------------------------------------- Persons

// PersonDetail is a band member or substitute in the Songbase person list.
type PersonDetail struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	FullName string   `json:"fullName"`
	IsMember bool     `json:"isMember"`
	Active   bool     `json:"active"`
	Roles    []string `json:"roles"`
	Notes    string   `json:"notes"`
	Songs    int      `json:"songs"` // read-only: arrangements this person sings in
	// Deletable is read-only: a substitute, or a member nothing refers to, see DeletePerson.
	Deletable bool `json:"deletable"`
	// Color on screens (lyrics, setlists, stage) and PrintColor on white paper; "" = none, nil on saving = unchanged.
	Color      *string `json:"color"`
	PrintColor *string `json:"printColor"`
	// Email is for invitations to gigs; nil on saving = unchanged, and for those who may not see it.
	Email *string `json:"email"`
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ListPersons returns all persons, also inactive ones.
func (s *Store) ListPersons(ctx context.Context) ([]PersonDetail, error) {
	list := []PersonDetail{}
	err := eachRow(ctx, s.db, `
		SELECT p.id, p.name, COALESCE(p.full_name, ''), p.is_member, p.is_active, COALESCE(p.notes, ''), COALESCE(p.color, ''), COALESCE(p.print_color, ''), COALESCE(p.email, ''),
		       COALESCE((SELECT group_concat(role) FROM person_role r WHERE r.person_id = p.id), ''),
		       (SELECT count(DISTINCT c.arrangement_id) FROM arrangement_cast_singer cs JOIN arrangement_cast c ON c.id = cs.cast_id
		         WHERE cs.person_id = p.id), p.is_member = 0 OR NOT `+personInUse+`
		FROM person p ORDER BY p.is_active DESC, p.is_member DESC, p.name COLLATE NOCASE`, nil, func(rows *sql.Rows) error {
		var p PersonDetail
		var roles string
		if err := rows.Scan(&p.ID, &p.Name, &p.FullName, &p.IsMember, &p.Active, &p.Notes, &p.Color, &p.PrintColor, &p.Email, &roles, &p.Songs, &p.Deletable); err != nil {
			return err
		}
		p.Roles = splitList(roles)
		list = append(list, p)
		return nil
	})
	return list, err
}

// SavePerson creates (p.ID == 0) or updates a person and returns the id.
func (s *Store) SavePerson(ctx context.Context, p *PersonDetail, user string) (int64, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return 0, invalid("the name is missing")
	}
	for _, r := range p.Roles {
		if !personRoles[r] {
			return 0, invalid("unknown role “{role}”", "role", r)
		}
	}
	for _, c := range []*string{p.Color, p.PrintColor} {
		if c != nil && *c != "" && !hexColor.MatchString(*c) {
			return 0, invalid("invalid color “{color}”", "color", *c)
		}
	}
	if p.Email != nil {
		*p.Email = strings.TrimSpace(*p.Email)
		if a, err := mail.ParseAddress(*p.Email); *p.Email != "" && (err != nil || a.Address != *p.Email || strings.ContainsAny(*p.Email, " \"")) {
			return 0, invalid("invalid e-mail address “{email}”", "email", *p.Email)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var scope undoScope
	if p.ID != 0 {
		scope.persons = []int64{p.ID}
	}
	rec, err := s.record(ctx, tx, user, scope)
	if err != nil {
		return 0, err
	}
	args := []any{p.Name, nullIfEmpty(p.FullName), p.IsMember, p.Active, nullIfEmpty(p.Notes)}
	id := p.ID
	action := "update"
	if id == 0 {
		action = "create"
		// Never the id of a deleted person: a user account or an undo step may still refer to it.
		res, err := tx.ExecContext(ctx, `INSERT INTO person(name, full_name, is_member, is_active, notes, id) VALUES (?,?,?,?,?,
			1 + max((SELECT COALESCE(max(id), 0) FROM person), (SELECT COALESCE(max(entity_id), 0) FROM change_log WHERE entity = 'person')))`, args...)
		if err != nil {
			return 0, uniqueErr(err, "“{name}” already exists", "name", p.Name)
		}
		id, _ = res.LastInsertId()
		rec.scope.persons = append(rec.scope.persons, id)
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE person SET name=?, full_name=?, is_member=?, is_active=?, notes=? WHERE id=?`, append(args, id)...)
		if err != nil {
			return 0, uniqueErr(err, "“{name}” already exists", "name", p.Name)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, ErrPersonNotFound
		}
	}
	for column, c := range map[string]*string{"color": p.Color, "print_color": p.PrintColor} {
		if c == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE person SET `+column+` = ? WHERE id = ?`, nullIfEmpty(strings.ToLower(*c)), id); err != nil {
			return 0, err
		}
	}
	if p.Email != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE person SET email = ? WHERE id = ?`, nullIfEmpty(*p.Email), id); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM person_role WHERE person_id = ?`, id); err != nil {
		return 0, err
	}
	for _, r := range p.Roles {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO person_role(person_id, role) VALUES (?,?)`, id, r); err != nil {
			return 0, err
		}
	}
	if err := logEntity(ctx, tx, "person", id, action, user, map[string]any{"name": p.Name}); err != nil {
		return 0, err
	}
	return id, rec.commit(ctx)
}

// personInUse is true for a person p that songs, gigs or, for members, lyrics (colors by person) refer to. A member who
// is only "not known yet" in a gig does not count: that is the same as having no entry there.
const personInUse = `(EXISTS (SELECT 1 FROM arrangement_cast_singer x WHERE x.person_id = p.id)
	OR EXISTS (SELECT 1 FROM arrangement_readiness x WHERE x.person_id = p.id)
	OR EXISTS (SELECT 1 FROM gig_participant x WHERE x.replaces_person_id = p.id
		OR (x.person_id = p.id AND (x.is_substitute = 1 OR x.attendance IS NOT 'open')))
	OR (p.is_member = 1 AND EXISTS (SELECT 1 FROM lyrics x WHERE instr(x.content_html, 'data-voice="p' || p.id || '"') > 0)))`

// DeletePerson removes a person. A substitute is taken out of the repertoire and the past gigs with their setlists, but
// has to stay while planned for a gig to come. A member of the band who is in use can only be set to inactive.
func (s *Store) DeletePerson(ctx context.Context, id int64, user string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var member bool
	err = tx.QueryRowContext(ctx, `SELECT is_member FROM person WHERE id = ?`, id).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPersonNotFound
	}
	if err != nil {
		return err
	}
	scope := undoScope{persons: []int64{id}}
	if !member {
		if scope.arrangements, err = personIDs(ctx, tx, `SELECT c.arrangement_id FROM arrangement_cast_singer cs JOIN arrangement_cast c ON c.id = cs.cast_id
			WHERE cs.person_id = ?1 UNION SELECT arrangement_id FROM arrangement_readiness WHERE person_id = ?1`, id); err != nil {
			return err
		}
		// Whoever stood in for them, back when they were a member, no longer replaces anybody.
		standIns, err := personIDs(ctx, tx, `SELECT DISTINCT person_id FROM gig_participant WHERE replaces_person_id = ? AND person_id <> ?`, id, id)
		if err != nil {
			return err
		}
		scope.persons = append(scope.persons, standIns...)
	}
	rec, err := s.record(ctx, tx, user, scope)
	if err != nil {
		return err
	}
	if !member {
		if err := removeSubstitute(ctx, tx, id, scope.arrangements); err != nil {
			return err
		}
	}
	name, used, err := deletePersonTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if used {
		return invalid("“{name}” is entered in songs, gigs or lyrics and cannot be deleted. Switch “active” off instead.", "name", name)
	}
	if err := logEntity(ctx, tx, "person", id, "delete", user, map[string]any{"name": name}); err != nil {
		return err
	}
	return rec.commit(ctx)
}

// removeSubstitute takes a substitute out of the given arrangements and all gigs, unless a gig to come needs them.
func removeSubstitute(ctx context.Context, tx *sql.Tx, id int64, arrangements []int64) error {
	var name string
	var planned []string
	// Gigs of today are still to come, and so are those without a date.
	err := eachRow(ctx, tx, `SELECT p.name, g.date, COALESCE(g.title, g.venue_name, '') FROM gig_participant x
		JOIN gig g ON g.id = x.gig_id JOIN person p ON p.id = x.person_id
		WHERE p.id = ? AND (x.is_substitute = 1 OR x.attendance IS NULL) AND g.state NOT IN ('cancelled','cancelled_band') AND (g.date = '' OR g.date >= ?)
		ORDER BY g.date = '', g.date, g.id`, []any{id, time.Now().Format(time.DateOnly)}, func(rows *sql.Rows) error {
		var date, title string
		if err := rows.Scan(&name, &date, &title); err != nil {
			return err
		}
		if d, err := time.Parse(time.DateOnly, date); err == nil {
			date = d.Format("02.01.2006")
		}
		planned = append(planned, strings.TrimSpace(date+" "+title))
		return nil
	})
	if err != nil {
		return err
	}
	if len(planned) > 0 {
		return invalid("“{name}” is planned for upcoming gigs and cannot be deleted: {gigs}", "name", name, "gigs", strings.Join(planned, ", "))
	}

	for _, a := range arrangements {
		casts, err := loadCasts(ctx, tx, a)
		if err != nil {
			return err
		}
		kept := []Cast{}
		for _, c := range casts {
			had := len(c.Singers)
			c.Singers = slices.DeleteFunc(c.Singers, func(p int64) bool { return p == id })
			if had > 0 && len(c.Singers) == 0 {
				continue // nobody left to sing it
			}
			c.Priority = len(kept) + 1
			kept = append(kept, c)
		}
		if err := writeCasts(ctx, tx, a, kept); err != nil {
			return err
		}
		// A new revision, so that forms still open elsewhere notice the change.
		if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET updated_at = ? WHERE id = ?`, now(), a); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement_readiness WHERE person_id = ?`, id); err != nil {
		return err
	}
	gigs, err := personIDs(ctx, tx, `SELECT DISTINCT gig_id FROM gig_participant WHERE person_id = ?1 OR replaces_person_id = ?1`, id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE gig_participant SET replaces_person_id = NULL WHERE replaces_person_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gig_participant WHERE person_id = ?`, id); err != nil {
		return err
	}
	return touchGigs(ctx, tx, gigs)
}

// deletePersonTx deletes the person unless they are in use.
func deletePersonTx(ctx context.Context, tx *sql.Tx, id int64) (name string, used bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT p.name, `+personInUse+` FROM person p WHERE p.id = ?`, id).Scan(&name, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrPersonNotFound
	}
	if err != nil || used {
		return name, used, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gig_participant WHERE person_id = ?`, id); err != nil { // only "not known yet"
		return name, false, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM person WHERE id = ?`, id)
	return name, false, err
}

// ---------------------------------------------------------------- helpers

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func eachRow(ctx context.Context, q queryer, query string, args []any, fn func(*sql.Rows) error) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func logEntity(ctx context.Context, tx *sql.Tx, entity string, id int64, action, user string, info map[string]any) error {
	info["by"] = user
	diff, _ := json.Marshal(info)
	_, err := tx.ExecContext(ctx, `INSERT INTO change_log(entity, entity_id, action, diff_json) VALUES (?, ?, ?, ?)`,
		entity, id, action, string(diff))
	return err
}

func uniqueErr(err error, text string, params ...any) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return invalid(text, params...)
	}
	return err
}

func nullIfZeroF(f float64) any {
	if f == 0 {
		return nil
	}
	return f
}
