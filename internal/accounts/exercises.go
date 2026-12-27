package accounts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Exercises are audio files of a single user, e.g. for warming up the voice, played as one list. They belong to the
// account and to no band: every query here asks for the user, and administrators see those of others neither.

const (
	maxListName      = 60
	maxExerciseTitle = 200
	// DefaultListName is the name of the list as long as its user has not chosen one.
	DefaultListName = "Warm-up"
)

// ErrNoExercise: the user has no such exercise, whether or not somebody else has.
var ErrNoExercise = msg.New("this exercise no longer exists")

// Exercise is one audio file.
type Exercise struct {
	ID    int64  `json:"id"` // never used again, also after deleting
	Title string `json:"title"`
	Size  int64  `json:"size"`
	Ext   string `json:"-"` // of the file, ".mp3"
}

// ExerciseList returns the name of the list, "" if the user has not chosen one, and the exercises in their order.
func (s *Store) ExerciseList(ctx context.Context, user int64) (string, []Exercise, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM exercise_list WHERE user_id = ?`, user).Scan(&name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, size, ext FROM exercise WHERE user_id = ? ORDER BY position, id`, user)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	list := []Exercise{}
	for rows.Next() {
		var e Exercise
		if err := rows.Scan(&e.ID, &e.Title, &e.Size, &e.Ext); err != nil {
			return "", nil, err
		}
		list = append(list, e)
	}
	return name, list, rows.Err()
}

// Exercise returns one exercise of the user.
func (s *Store) Exercise(ctx context.Context, user, id int64) (Exercise, error) {
	e := Exercise{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT title, size, ext FROM exercise WHERE id = ? AND user_id = ?`, id, user).Scan(&e.Title, &e.Size, &e.Ext)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNoExercise
	}
	return e, err
}

func cleanText(text string, max int) (string, error) {
	text = strings.Join(strings.Fields(strings.ToValidUTF8(text, "")), " ")
	if text == "" {
		return "", invalid("please enter a name")
	}
	if utf8.RuneCountInString(text) > max {
		return "", invalid("a text is too long (max. {max} characters)", "max", max)
	}
	return text, nil
}

// AddExercise puts an exercise at the end of the list and sets e.ID. place puts the file in its place; if that fails,
// nothing is added. listName is the name of a list that has none yet.
func (s *Store) AddExercise(ctx context.Context, user int64, e *Exercise, listName string, place func(id int64) error) error {
	title, err := cleanText(e.Title, maxExerciseTitle)
	if err != nil {
		return err
	}
	e.Title = title
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO exercise(user_id, title, ext, size, position)
			SELECT id, ?, ?, ?, (SELECT coalesce(max(position), 0) + 1 FROM exercise WHERE user_id = user.id) FROM user WHERE id = ?`, e.Title, e.Ext, e.Size, user)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if e.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		if name, err := cleanText(listName, maxListName); err == nil {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO exercise_list(user_id, name) VALUES (?, ?)`, user, name); err != nil {
				return err
			}
		}
		return place(e.ID)
	})
}

// RenameExerciseList names the list of the user.
func (s *Store) RenameExerciseList(ctx context.Context, user int64, name string) error {
	name, err := cleanText(name, maxListName)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO exercise_list(user_id, name) VALUES (?, ?)
		ON CONFLICT(user_id) DO UPDATE SET name = excluded.name`, user, name)
	return err
}

// RenameExercise changes the title.
func (s *Store) RenameExercise(ctx context.Context, user, id int64, title string) error {
	title, err := cleanText(title, maxExerciseTitle)
	if err != nil {
		return err
	}
	return changedExercise(s.db.ExecContext(ctx, `UPDATE exercise SET title = ? WHERE id = ? AND user_id = ?`, title, id, user))
}

// OrderExercises puts the exercises of the user in the order of ids.
func (s *Store) OrderExercises(ctx context.Context, user int64, ids []int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for i, id := range ids {
			if err := changedExercise(tx.ExecContext(ctx, `UPDATE exercise SET position = ? WHERE id = ? AND user_id = ?`, i+1, id, user)); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteExercise removes the entry; the file is up to the caller.
func (s *Store) DeleteExercise(ctx context.Context, user, id int64) error {
	return changedExercise(s.db.ExecContext(ctx, `DELETE FROM exercise WHERE id = ? AND user_id = ?`, id, user))
}

func changedExercise(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNoExercise
}
