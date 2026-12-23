package editor

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

// Bulk changes for several arrangements at once (multi-selection in the Repertoire).

// BulkChange lists the fields to set; nil means "leave as it is".
// Kind, Genre and GemaRelevant belong to the work, so they also change the other arrangements of that work.
type BulkChange struct {
	Active       *bool   `json:"active"`
	AcousticOK   *bool   `json:"acousticOk"`
	GemaRelevant *bool   `json:"gemaRelevant"`
	Kind         *string `json:"kind"`
	Genre        *string `json:"genre"`
	StartBy      *string `json:"startBy"`
	// Substitute person id -> yes, no, prep, partial; "" removes the entry.
	Readiness map[string]string `json:"readiness"`
}

// BulkRequest is the body of the bulk endpoints.
type BulkRequest struct {
	IDs []int64    `json:"ids"`
	Set BulkChange `json:"set"`
}

// SkippedSong is an arrangement that a bulk delete left in place.
type SkippedSong struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	UsedIn int    `json:"usedIn"`
}

// BulkDeleteResult tells which arrangements were deleted and which stay because setlists use them.
type BulkDeleteResult struct {
	Deleted []int64       `json:"deleted"`
	Skipped []SkippedSong `json:"skipped"`
}

const maxBulk = 2000

func checkIDs(ids []int64) error {
	if len(ids) == 0 {
		return invalid("no songs selected")
	}
	if len(ids) > maxBulk {
		return invalid("too many songs at once (at most {max})", "max", maxBulk)
	}
	return nil
}

func (c *BulkChange) normalize() error {
	if c.Kind != nil && !songKinds[*c.Kind] {
		return invalid("unknown type “{kind}”", "kind", *c.Kind)
	}
	for _, p := range []*string{c.Genre, c.StartBy} {
		if p != nil {
			*p = strings.TrimSpace(*p)
		}
	}
	for pid, r := range c.Readiness {
		if r != "" && !readinessKinds[r] {
			return invalid("unknown answer “{value}” for a substitute", "value", r)
		}
		if _, err := strconv.ParseInt(pid, 10, 64); err != nil {
			return invalid("invalid person “{person}”", "person", pid)
		}
	}
	if c.Active == nil && c.AcousticOK == nil && c.GemaRelevant == nil && c.Kind == nil && c.Genre == nil &&
		c.StartBy == nil && len(c.Readiness) == 0 {
		return invalid("no change selected")
	}
	return nil
}

// BulkUpdate applies change to all arrangements in ids (all or none). It returns the number of arrangements.
func (s *Store) BulkUpdate(ctx context.Context, ids []int64, change BulkChange, user string) (int, error) {
	if err := checkIDs(ids); err != nil {
		return 0, err
	}
	if err := change.normalize(); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rec, err := s.record(ctx, tx, user, undoScope{arrangements: ids})
	if err != nil {
		return 0, err
	}
	ts := now()
	songs := map[int64]bool{}
	for _, id := range ids {
		var songID int64
		err := tx.QueryRowContext(ctx, `SELECT song_id FROM arrangement WHERE id = ?`, id).Scan(&songID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrSongNotFound
		}
		if err != nil {
			return 0, err
		}
		songs[songID] = true

		sets, args := []string{"updated_at = ?"}, []any{ts}
		if change.Active != nil {
			sets, args = append(sets, "is_active = ?"), append(args, *change.Active)
		}
		if change.AcousticOK != nil {
			sets, args = append(sets, "is_acoustic_ok = ?"), append(args, *change.AcousticOK)
		}
		if change.StartBy != nil {
			sets, args = append(sets, "start_by = ?"), append(args, nullIfEmpty(*change.StartBy))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, id)...); err != nil {
			return 0, err
		}
		for pid, r := range change.Readiness {
			n, _ := strconv.ParseInt(pid, 10, 64)
			if r == "" {
				_, err = tx.ExecContext(ctx, `DELETE FROM arrangement_readiness WHERE arrangement_id = ? AND person_id = ?`, id, n)
			} else {
				// Keep a note that is already there, change only the value.
				_, err = tx.ExecContext(ctx, `INSERT INTO arrangement_readiness(arrangement_id, person_id, readiness) VALUES (?,?,?)
					ON CONFLICT(arrangement_id, person_id) DO UPDATE SET readiness = excluded.readiness`, id, n, r)
			}
			if err != nil {
				return 0, foreignKey(err, "unknown substitute {person}", "person", pid)
			}
		}
		if err := logEntity(ctx, tx, "arrangement", id, "update", user, map[string]any{"bulk": len(ids)}); err != nil {
			return 0, err
		}
	}
	if change.Kind != nil || change.Genre != nil || change.GemaRelevant != nil {
		sets, args := []string{"updated_at = ?"}, []any{ts}
		if change.Kind != nil {
			sets, args = append(sets, "kind = ?"), append(args, *change.Kind)
		}
		if change.Genre != nil {
			sets, args = append(sets, "genre = ?"), append(args, nullIfEmpty(*change.Genre))
		}
		if change.GemaRelevant != nil {
			sets, args = append(sets, "gema_relevant = ?"), append(args, *change.GemaRelevant)
		}
		for songID := range songs {
			if _, err := tx.ExecContext(ctx, `UPDATE song SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, songID)...); err != nil {
				return 0, err
			}
		}
	}
	return len(ids), rec.commit(ctx)
}

// BulkDelete deletes the arrangements in ids that no setlist uses and reports the others.
func (s *Store) BulkDelete(ctx context.Context, ids []int64, user string) (*BulkDeleteResult, error) {
	if err := checkIDs(ids); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rec, err := s.record(ctx, tx, user, undoScope{arrangements: ids})
	if err != nil {
		return nil, err
	}
	res := &BulkDeleteResult{Deleted: []int64{}, Skipped: []SkippedSong{}}
	for _, id := range ids {
		title, used, err := deleteSongTx(ctx, tx, id, user)
		if errors.Is(err, ErrSongNotFound) {
			continue // already gone
		}
		if err != nil {
			return nil, err
		}
		if used > 0 {
			res.Skipped = append(res.Skipped, SkippedSong{ID: id, Title: title, UsedIn: used})
			continue
		}
		res.Deleted = append(res.Deleted, id)
	}
	return res, rec.commit(ctx)
}

// deleteSongTx deletes one arrangement unless setlists use it (then it returns used > 0 and changes nothing).
func deleteSongTx(ctx context.Context, tx *sql.Tx, id int64, user string) (title string, used int, err error) {
	var songID int64
	err = tx.QueryRowContext(ctx, `SELECT song_id, stage_title,
		(SELECT count(DISTINCT sec.setlist_id) FROM setlist_entry e JOIN setlist_section sec ON sec.id = e.section_id WHERE e.arrangement_id = a.id)
		FROM arrangement a WHERE id = ?`, id).Scan(&songID, &title, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrSongNotFound
	}
	if err != nil || used > 0 {
		return title, used, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement WHERE id = ?`, id); err != nil {
		return title, 0, err
	}
	if err := deleteOrphanSong(ctx, tx, songID); err != nil {
		return title, 0, err
	}
	return title, 0, logEntity(ctx, tx, "arrangement", id, "delete", user, map[string]any{"title": title})
}
