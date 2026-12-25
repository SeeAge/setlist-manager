package editor

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// PracticeMark is a passage of a song that a user practices in a loop. It belongs to the song and not to one
// recording, because the recordings of a song usually run alike. Everybody has their own.
type PracticeMark struct {
	ID      int64  `json:"id"`
	SongID  int64  `json:"songId"` // arrangement
	Name    string `json:"name"`
	StartMS int64  `json:"startMs"`
	EndMS   int64  `json:"endMs"`
}

const (
	maxMarkName  = 40
	minMarkMS    = 500 // as in ui/js/player-core.js (MIN_PASSAGE)
	maxMarkMS    = 24 * 60 * 60 * 1000
	maxSongMarks = 50 // per user and song
)

// ErrMarkNotFound: there is no such mark, or it belongs to somebody else.
var ErrMarkNotFound = ErrNotFound

func (m *PracticeMark) check() error {
	m.Name = strings.TrimSpace(m.Name)
	switch {
	case m.Name == "" || utf8.RuneCountInString(m.Name) > maxMarkName:
		return invalid("please enter a name with at most {max} characters", "max", maxMarkName)
	case m.StartMS < 0 || m.EndMS > maxMarkMS || m.EndMS-m.StartMS < minMarkMS:
		return invalid("the end of the passage has to be after its start")
	}
	return nil
}

// Marks returns all passages of a user, by song and time. user is accounts.User.ID, 0 without login.
func (s *Store) Marks(ctx context.Context, user int64) ([]PracticeMark, error) {
	out := []PracticeMark{}
	err := eachRow(ctx, s.db, `SELECT id, arrangement_id, name, start_ms, end_ms FROM practice_mark
		WHERE user_id = ? ORDER BY arrangement_id, start_ms, end_ms, id`, []any{user}, func(rows *sql.Rows) error {
		var m PracticeMark
		err := rows.Scan(&m.ID, &m.SongID, &m.Name, &m.StartMS, &m.EndMS)
		out = append(out, m)
		return err
	})
	return out, err
}

// AddMark saves a new passage and sets m.ID.
func (s *Store) AddMark(ctx context.Context, user int64, m *PracticeMark) error {
	if err := m.check(); err != nil {
		return err
	}
	var exists bool
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM arrangement WHERE id = ?1),
		(SELECT count(*) FROM practice_mark WHERE arrangement_id = ?1 AND user_id = ?2)`, m.SongID, user).Scan(&exists, &n); err != nil {
		return err
	}
	if !exists {
		return ErrSongNotFound
	}
	if n >= maxSongMarks {
		return invalid("a song can have at most {max} passages", "max", maxSongMarks)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO practice_mark(user_id, arrangement_id, name, start_ms, end_ms) VALUES (?,?,?,?,?)`,
		user, m.SongID, m.Name, m.StartMS, m.EndMS)
	if err != nil {
		return err
	}
	m.ID, err = res.LastInsertId()
	return err
}

// UpdateMark changes name and times of a passage; its song stays.
func (s *Store) UpdateMark(ctx context.Context, user int64, m *PracticeMark) error {
	if err := m.check(); err != nil {
		return err
	}
	err := s.db.QueryRowContext(ctx, `UPDATE practice_mark SET name = ?, start_ms = ?, end_ms = ? WHERE id = ? AND user_id = ? RETURNING arrangement_id`,
		m.Name, m.StartMS, m.EndMS, m.ID, user).Scan(&m.SongID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMarkNotFound
	}
	return err
}

// DeleteMark removes a passage.
func (s *Store) DeleteMark(ctx context.Context, user, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM practice_mark WHERE id = ? AND user_id = ?`, id, user)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrMarkNotFound
	}
	return nil
}

// DeleteMarksOf removes the passages of a deleted user: the ID may be given to somebody else later.
func (s *Store) DeleteMarksOf(ctx context.Context, user int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM practice_mark WHERE user_id = ?`, user)
	return err
}
