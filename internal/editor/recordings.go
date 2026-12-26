package editor

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/recording"
)

// Recording is one audio file of an arrangement: the original, a transposed one, a rehearsal, karaoke ...
type Recording struct {
	MediaID int64  `json:"mediaId"` // file (/api/media/<id>)
	Kind    string `json:"kind"`    // see package recording
	Label   string `json:"label,omitempty"`
	Path    string `json:"path"`              // below the MP3 folder, "app:/…" = uploaded (package media)
	Default bool   `json:"default,omitempty"` // played in Practice unless the user chose another one
	Linked  bool   `json:"linked"`            // the file is there
	Size    int64  `json:"size,omitempty"`
	Version string `json:"version,omitempty"` // changes when the file changes
}

const maxRecordingLabel = 60

// RecordingFor returns the recording to play for a cast: the one at its pitch, nil = the default one. Karaoke, rehearsals and
// second voices only take the place of a default of the same kind. missing: the default one is known to be at another pitch,
// but there is none at that of the cast.
func (a *Arrangement) RecordingFor(c *Cast) (r *Recording, missing bool) {
	if c == nil {
		return nil, false
	}
	want, ok := recording.CastShift(c.Pitch)
	if !ok {
		// No entry means "as the original" only if other casts of the song have one; else it was just never filled in.
		if strings.TrimSpace(c.Pitch) != "" || !slices.ContainsFunc(a.Casts, func(x Cast) bool { _, ok := recording.CastShift(x.Pitch); return ok }) {
			return nil, false
		}
	}
	kind := ""
	for i := range a.Recordings {
		d := &a.Recordings[i]
		if !d.Default || !d.Linked {
			continue
		}
		have, ok := recording.FileShift(d.Kind, d.Label, d.Path)
		if !ok || have == want {
			return nil, false
		}
		kind, missing = d.Kind, true
	}
	studio := func(kind string) bool {
		return kind == "" || kind == recording.Original || kind == recording.Transposed
	}
	for i := range a.Recordings {
		x := &a.Recordings[i]
		if !x.Linked || x.Kind != kind && !(studio(kind) && studio(x.Kind)) {
			continue
		}
		if n, ok := recording.FileShift(x.Kind, x.Label, x.Path); ok && n == want {
			return x, false
		}
	}
	return nil, missing
}

// loadRecordings returns the recordings by arrangement.
func loadRecordings(ctx context.Context, q queryer) (map[int64][]Recording, error) {
	out := map[int64][]Recording{}
	err := eachRow(ctx, q, `
		SELECT r.arrangement_id, r.media_file_id, r.kind, COALESCE(r.label, ''), COALESCE(m.source_path, m.legacy_ref, ''),
		       COALESCE(a.audio_file_id = r.media_file_id, 0), m.status = 'linked', COALESCE(m.size_bytes, 0), COALESCE(m.etag, '')
		FROM recording r JOIN arrangement a ON a.id = r.arrangement_id JOIN media_file m ON m.id = r.media_file_id
		ORDER BY r.arrangement_id, CASE r.kind WHEN 'original' THEN 0 WHEN 'transposed' THEN 1 WHEN 'live' THEN 2 WHEN 'karaoke' THEN 3 ELSE 4 END,
		         COALESCE(m.source_path, m.legacy_ref) COLLATE NOCASE, r.media_file_id`, nil, func(rows *sql.Rows) error {
		var id int64
		var r Recording
		if err := rows.Scan(&id, &r.MediaID, &r.Kind, &r.Label, &r.Path, &r.Default, &r.Linked, &r.Size, &r.Version); err != nil {
			return err
		}
		out[id] = append(out[id], r)
		return nil
	})
	return out, err
}

// RecordingSong is a row of the audio page.
type RecordingSong struct {
	ID         int64       `json:"id"`
	SongID     int64       `json:"songId"` // the same for all versions of a song
	Title      string      `json:"title"`
	Artist     string      `json:"artist"`
	Active     bool        `json:"active"`
	Shifts     []int       `json:"shifts,omitempty"` // semitones the singers sing it higher or lower, the first cast first
	Recordings []Recording `json:"recordings"`
}

// ListRecordings returns all songs and medleys with their recordings.
func (s *Store) ListRecordings(ctx context.Context) ([]RecordingSong, error) {
	recs, err := loadRecordings(ctx, s.db)
	if err != nil {
		return nil, err
	}
	shifts := map[int64][]int{}
	err = eachRow(ctx, s.db, `SELECT arrangement_id, pitch_shift FROM arrangement_cast WHERE pitch_shift IS NOT NULL ORDER BY arrangement_id, priority, id`, nil,
		func(rows *sql.Rows) error {
			var id int64
			var shift string
			if err := rows.Scan(&id, &shift); err != nil {
				return err
			}
			if n := recording.Semitones(shift); n != 0 && !slices.Contains(shifts[id], n) {
				shifts[id] = append(shifts[id], n)
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	list := []RecordingSong{}
	err = eachRow(ctx, s.db, `SELECT a.id, a.song_id, a.stage_title, COALESCE(s.artist, ''), a.is_active FROM arrangement a JOIN song s ON s.id = a.song_id
		WHERE s.kind IN ('song', 'medley') ORDER BY a.stage_title COLLATE NOCASE`, nil, func(rows *sql.Rows) error {
		var x RecordingSong
		if err := rows.Scan(&x.ID, &x.SongID, &x.Title, &x.Artist, &x.Active); err != nil {
			return err
		}
		x.Shifts = shifts[x.ID]
		x.Recordings = append([]Recording{}, recs[x.ID]...)
		list = append(list, x)
		return nil
	})
	return list, err
}

// FindRecording returns one recording of a song.
func (s *Store) FindRecording(ctx context.Context, arrangementID, mediaID int64) (Recording, error) {
	recs, err := loadRecordings(ctx, s.db)
	if err != nil {
		return Recording{}, err
	}
	for _, r := range recs[arrangementID] {
		if r.MediaID == mediaID {
			return r, nil
		}
	}
	return Recording{}, ErrSongNotFound
}

// UnassignedFile is a file of the MP3 folder that no song uses, with the songs it seems to belong to.
type UnassignedFile struct {
	Path  string  `json:"path"`
	Kind  string  `json:"kind"`
	Label string  `json:"label,omitempty"`
	Songs []int64 `json:"songs"`
}

// UnassignedFiles returns those of files (paths below the MP3 folder) that no song uses.
func (s *Store) UnassignedFiles(ctx context.Context, files []string) ([]UnassignedFile, error) {
	songs, err := s.ListRecordings(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	var all, active []recording.Song
	for _, x := range songs {
		k := recording.Song{ID: x.ID, Title: x.Title, Artist: x.Artist}
		for _, r := range x.Recordings {
			k.Files = append(k.Files, r.Path)
			if r.Linked {
				used[r.Path] = true
			}
		}
		if x.Active {
			active = append(active, k)
		}
		all = append(all, k)
	}
	// Songs that are no longer in the repertoire are suggested only if none of the others fits.
	m, former := recording.NewMatcher(active), recording.NewMatcher(all)
	out := []UnassignedFile{}
	for _, f := range files {
		if used[f] {
			continue
		}
		ids := m.Match(f)
		if len(ids) == 0 {
			ids = former.Match(f)
		}
		u := UnassignedFile{Path: f, Songs: append([]int64{}, ids...)}
		u.Kind, u.Label = recording.Guess(f)
		out = append(out, u)
	}
	return out, nil
}

// NewRecording assigns a file to an arrangement.
type NewRecording struct {
	ArrangementID int64  `json:"arrangementId"`
	Path          string `json:"path"`
	Kind          string `json:"kind"`
	Label         string `json:"label"`
	Default       bool   `json:"default,omitempty"` // Practice plays this one from now on
}

func checkRecording(kind string, label *string) error {
	*label = strings.TrimSpace(*label)
	if !recording.Valid(kind) {
		return invalid("unknown type “{kind}”", "kind", kind)
	}
	if utf8.RuneCountInString(*label) > maxRecordingLabel {
		return invalid("the name may have at most {max} characters", "max", maxRecordingLabel)
	}
	return nil
}

// AddRecordings assigns files to songs, all or none. A song without recordings gets its first one as the default,
// the original before the others.
func (s *Store) AddRecordings(ctx context.Context, list []NewRecording, user string) error {
	var scope undoScope
	for i := range list {
		if err := checkRecording(list[i].Kind, &list[i].Label); err != nil {
			return err
		}
		scope.arrangements = append(scope.arrangements, list[i].ArrangementID)
	}
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b NewRecording) int {
		return slices.Index(recording.Kinds, a.Kind) - slices.Index(recording.Kinds, b.Kind)
	})
	return s.changeRecordings(ctx, scope, user, func(tx *sql.Tx) error {
		for _, r := range list {
			media, err := mediaFor(ctx, tx, "audio", r.Path, sql.NullInt64{})
			if err != nil {
				return err
			}
			if media == nil {
				return invalid("no file chosen")
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO recording(arrangement_id, media_file_id, kind, label) VALUES (?,?,?,?)
				ON CONFLICT DO UPDATE SET kind = excluded.kind, label = excluded.label`, r.ArrangementID, media, r.Kind, nullIfEmpty(r.Label)); err != nil {
				return foreignKey(err, "the song no longer exists")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET audio_file_id = ?1, updated_at = ?2 WHERE id = ?3 AND (audio_file_id IS NULL OR ?4 AND audio_file_id <> ?1)`,
				media, now(), r.ArrangementID, r.Default); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateRecording changes kind and label and, with r.Default, makes the recording the one Practice plays.
func (s *Store) UpdateRecording(ctx context.Context, arrangementID int64, r Recording, user string) error {
	if err := checkRecording(r.Kind, &r.Label); err != nil {
		return err
	}
	return s.changeRecordings(ctx, undoScope{arrangements: []int64{arrangementID}}, user, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE recording SET kind = ?, label = ? WHERE arrangement_id = ? AND media_file_id = ?`,
			r.Kind, nullIfEmpty(r.Label), arrangementID, r.MediaID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrSongNotFound
		}
		if !r.Default {
			return nil
		}
		// A new revision only if something changed, so that open forms of the repertoire notice it.
		_, err = tx.ExecContext(ctx, `UPDATE arrangement SET audio_file_id = ?1, updated_at = ?2 WHERE id = ?3 AND audio_file_id IS NOT ?1`,
			r.MediaID, now(), arrangementID)
		return err
	})
}

// RemoveRecording takes a file away from a song; the file itself stays. If it was the default, the next one takes over.
func (s *Store) RemoveRecording(ctx context.Context, arrangementID, mediaID int64, user string) error {
	return s.changeRecordings(ctx, undoScope{arrangements: []int64{arrangementID}}, user, func(tx *sql.Tx) error {
		return removeRecording(ctx, tx, arrangementID, mediaID)
	})
}

func removeRecording(ctx context.Context, tx *sql.Tx, arrangementID, mediaID int64) error {
	res, err := tx.ExecContext(ctx, `DELETE FROM recording WHERE arrangement_id = ? AND media_file_id = ?`, arrangementID, mediaID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSongNotFound
	}
	recs, err := loadRecordings(ctx, tx)
	if err != nil {
		return err
	}
	var next any
	if left := recs[arrangementID]; len(left) > 0 {
		next = left[0].MediaID
	}
	_, err = tx.ExecContext(ctx, `UPDATE arrangement SET audio_file_id = ?, updated_at = ? WHERE id = ? AND audio_file_id = ?`,
		next, now(), arrangementID, mediaID)
	return err
}

// FileRenamed keeps the songs of an uploaded file after it got another name. Renaming is no step for undo.
func (s *Store) FileRenamed(ctx context.Context, from, to, user string) error {
	return s.fileChanged(ctx, from, user, func(tx *sql.Tx, id int64) error {
		// An entry that still has the new name belongs to a file that is gone; the next scan merges it into this one.
		if _, err := tx.ExecContext(ctx, `UPDATE media_file SET source_path = NULL, legacy_ref = ?1 WHERE id <> ?2 AND kind = 'audio' AND source_path = ?1`,
			to, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE media_file SET source_path = ?, legacy_ref = ? WHERE id = ?`, to, to, id)
		return err
	})
}

// FileDeleted takes an uploaded file that is gone away from all songs.
// Its entry stays, so that steps from before can still be undone.
func (s *Store) FileDeleted(ctx context.Context, path, user string) error {
	return s.fileChanged(ctx, path, user, func(tx *sql.Tx, id int64) error {
		var songs []int64
		if err := eachRow(ctx, tx, `SELECT arrangement_id FROM recording WHERE media_file_id = ?`, []any{id}, func(rows *sql.Rows) error {
			var a int64
			err := rows.Scan(&a)
			songs = append(songs, a)
			return err
		}); err != nil {
			return err
		}
		for _, a := range songs {
			if err := removeRecording(ctx, tx, a, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE media_file SET status = 'missing' WHERE id = ?`, id)
		return err
	})
}

// fileChanged runs change with the entry of the file; without an entry no song uses it and nothing is to do.
func (s *Store) fileChanged(ctx context.Context, path, user string, change func(tx *sql.Tx, id int64) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ids []int64
	if err := eachRow(ctx, tx, `SELECT id FROM media_file WHERE kind = 'audio' AND source_path = ?1 OR kind = 'audio' AND source_path IS NULL AND legacy_ref = ?1`,
		[]any{path}, func(rows *sql.Rows) error {
			var id int64
			err := rows.Scan(&id)
			ids = append(ids, id)
			return err
		}); err != nil {
		return err
	}
	for _, id := range ids {
		// Open forms of the repertoire hold the old name; the new revision makes them reload.
		if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET updated_at = ? WHERE audio_file_id = ?`, now(), id); err != nil {
			return err
		}
		if err := change(tx, id); err != nil {
			return err
		}
		if err := logEntity(ctx, tx, "media_file", id, "update", user, map[string]any{"file": path}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) changeRecordings(ctx context.Context, scope undoScope, user string, change func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rec, err := s.record(ctx, tx, user, scope)
	if err != nil {
		return err
	}
	if err := change(tx); err != nil {
		return err
	}
	logged := map[int64]bool{}
	for _, id := range scope.arrangements {
		if logged[id] {
			continue
		}
		logged[id] = true
		if err := logEntity(ctx, tx, "arrangement", id, "update", user, map[string]any{"recordings": true}); err != nil {
			return err
		}
	}
	return rec.commit(ctx)
}

// addDefaultRecording makes sure the MP3 of an arrangement is among its recordings.
func addDefaultRecording(ctx context.Context, tx *sql.Tx, arrangementID int64) error {
	var media int64
	var path string
	err := tx.QueryRowContext(ctx, `SELECT m.id, COALESCE(m.source_path, m.legacy_ref, '') FROM arrangement a JOIN media_file m ON m.id = a.audio_file_id
		WHERE a.id = ?`, arrangementID).Scan(&media, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	kind, label := recording.Guess(path)
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO recording(arrangement_id, media_file_id, kind, label) VALUES (?,?,?,?)`,
		arrangementID, media, kind, nullIfEmpty(label))
	return err
}

// TagNamer reads title and artist from the names of files, with the help of the songs. files are all the band has.
func (s *Store) TagNamer(ctx context.Context, files []string) (*recording.Namer, error) {
	list, err := s.ListRecordings(ctx)
	if err != nil {
		return nil, err
	}
	songs := make([]recording.Song, len(list))
	for i, x := range list {
		songs[i] = recording.Song{ID: x.ID, Title: x.Title, Artist: x.Artist}
		for _, r := range x.Recordings {
			songs[i].Files = append(songs[i].Files, r.Path)
		}
	}
	return recording.NewNamer(songs, files), nil
}
