package editor

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Undo and redo in the Repertoire.
//
// Every change of songs or persons is recorded as a step: the rows it added, removed or changed. Undoing a step
// puts back exactly these values, so what other people changed elsewhere in the meantime stays. If one of
// the values themselves was changed since, the step is refused. Undoing is itself recorded as a step; undoing
// that one is the redo. Steps live in memory only, the browser keeps their order.

// ErrStepNotFound is returned for steps that are too old, from before a restart, or made by someone else.
var ErrStepNotFound error = msg.New("this step can no longer be undone").Of(ErrNotFound)

// ErrStepConflict is returned when the values of the step were changed again since.
var ErrStepConflict = msg.New("this has been changed elsewhere in the meantime")

const maxSteps = 1000

type stepKey struct{}

// WithStep returns a context in which the next change by the store is recorded; *step gets its id,
// or stays 0 when nothing changed.
func WithStep(ctx context.Context, step *int64) context.Context {
	return context.WithValue(ctx, stepKey{}, step)
}

// undoTable describes a table whose rows steps contain. keys: number of leading key columns in cols.
type undoTable struct {
	name  string
	cols  []string
	keys  int
	where string // rows of a scope; ?1 arrangements, ?2 songs, ?3 persons (JSON arrays of ids)
}

const (
	inArrangements = `IN (SELECT value FROM json_each(?1))`
	inSongs        = `IN (SELECT value FROM json_each(?2))`
	inPersons      = `IN (SELECT value FROM json_each(?3))`
)

// Parents before children. updated_at is left out: it is set anew by every undo.
var undoTables = []undoTable{
	{"person", []string{"id", "name", "full_name", "is_member", "is_active", "notes", "color", "print_color", "email"}, 1, `id ` + inPersons},
	{"song", []string{"id", "kind", "artist", "title", "year", "genre", "bpm", "original_title", "is_own_work", "gema_relevant",
		"notes", "created_at"}, 1, `id ` + inSongs},
	{"arrangement", []string{"id", "song_id", "stage_title", "variant_label", "duration_sec", "solos_info", "stage_light", "start_by",
		"comment", "is_acoustic_ok", "audio_file_id", "lyrics_file_id", "is_active", "sort_key", "created_at"}, 1, `id ` + inArrangements},
	{"arrangement_cast", []string{"id", "arrangement_id", "priority", "singer_mode", "pitch_shift", "guitar_tuning", "song_key",
		"bass_tuning", "start_note", "is_duet", "lyrics_id"}, 1, `arrangement_id ` + inArrangements},
	{"arrangement_cast_singer", []string{"cast_id", "person_id", "position"}, 2,
		`cast_id IN (SELECT id FROM arrangement_cast WHERE arrangement_id ` + inArrangements + `)`},
	{"arrangement_readiness", []string{"arrangement_id", "person_id", "readiness", "note"}, 2, `arrangement_id ` + inArrangements},
	{"arrangement_lyrics", []string{"arrangement_id", "lyrics_id", "position"}, 2, `arrangement_id ` + inArrangements},
	{"arrangement_sheet", []string{"arrangement_id", "sheet_id"}, 2, `arrangement_id ` + inArrangements},
	{"recording", []string{"arrangement_id", "media_file_id", "kind", "label"}, 2, `arrangement_id ` + inArrangements},
	{"practice_mark", []string{"id", "user_id", "arrangement_id", "name", "start_ms", "end_ms"}, 1, `arrangement_id ` + inArrangements},
	{"transition", []string{"from_arrangement_id", "to_arrangement_id", "note"}, 2,
		`from_arrangement_id ` + inArrangements + ` OR to_arrangement_id ` + inArrangements},
	{"medley_part", []string{"medley_song_id", "position", "part_song_id", "artist", "title"}, 2, `medley_song_id ` + inSongs},
	{"person_role", []string{"person_id", "role"}, 2, `person_id ` + inPersons},
	// Deleting a substitute takes them out of the past gigs.
	{"gig_participant", []string{"gig_id", "person_id", "role", "is_substitute", "replaces_person_id", "attendance"}, 2, `person_id ` + inPersons},
	// Only the pinned cast: removing a cast resets it, bringing the cast back restores it.
	{"setlist_entry", []string{"id", "cast_id"}, 1, `arrangement_id ` + inArrangements},
}

const (
	tPerson = iota
	tSong
	tArrangement
	tCast
	tFirstChild      // tables from here to tPins are plain child rows
	tGigs       = 13 // gig_participant
	tPins       = 14
)

type rowKey struct {
	table int
	a, b  any
}

// rowChange is one row before and after a step; nil = the row does not exist.
type rowChange struct {
	key      rowKey
	old, new []any
}

type undoScope struct{ arrangements, songs, persons []int64 }

type undoStep struct {
	user    string
	scope   undoScope
	changes []rowChange
}

type undoLog struct {
	mu     sync.Mutex
	lastID int64
	steps  map[int64]*undoStep
}

func (l *undoLog) add(st *undoStep) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.steps == nil {
		l.steps = map[int64]*undoStep{}
		// Ids from before a restart must not match new steps.
		l.lastID = time.Now().UnixMilli()
	}
	l.lastID++
	l.steps[l.lastID] = st
	delete(l.steps, l.lastID-maxSteps)
	return l.lastID
}

func (l *undoLog) get(id int64) *undoStep {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.steps[id]
}

func (l *undoLog) remove(id int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.steps, id)
}

// recorder notes the rows of scope before a change and, on commit, stores the difference as a step.
type recorder struct {
	s      *Store
	tx     *sql.Tx
	user   string
	out    *int64 // nil = not recording
	scope  undoScope
	before map[rowKey][]any
}

// record starts recording inside tx, before anything is changed. scope must contain everything the change can
// touch; the works of its arrangements are added. Rows created later are added to rec.scope before commit.
func (s *Store) record(ctx context.Context, tx *sql.Tx, user string, scope undoScope) (*recorder, error) {
	out, _ := ctx.Value(stepKey{}).(*int64)
	rec := &recorder{s: s, tx: tx, user: user, out: out, scope: scope}
	if out == nil {
		return rec, nil
	}
	err := eachRow(ctx, tx, `SELECT DISTINCT song_id FROM arrangement WHERE id `+inArrangements, []any{idList(scope.arrangements)},
		func(rows *sql.Rows) error {
			var id int64
			err := rows.Scan(&id)
			rec.scope.songs = append(rec.scope.songs, id)
			return err
		})
	if err != nil {
		return nil, err
	}
	rec.before, err = capture(ctx, tx, rec.scope)
	return rec, err
}

// commit commits the transaction and stores the step.
func (r *recorder) commit(ctx context.Context) error {
	if r.out == nil {
		return r.tx.Commit()
	}
	after, err := capture(ctx, r.tx, r.scope)
	if err != nil {
		return err
	}
	if err := r.tx.Commit(); err != nil {
		return err
	}
	st := &undoStep{user: r.user, scope: r.scope}
	for k, old := range r.before {
		if now := after[k]; !sameRow(old, now) {
			st.changes = append(st.changes, rowChange{k, old, now})
		}
	}
	for k, now := range after {
		if r.before[k] == nil {
			st.changes = append(st.changes, rowChange{k, nil, now})
		}
	}
	if len(st.changes) > 0 {
		*r.out = r.s.undo.add(st)
	}
	return nil
}

func capture(ctx context.Context, q queryer, scope undoScope) (map[rowKey][]any, error) {
	state := map[rowKey][]any{}
	args := []any{idList(scope.arrangements), idList(scope.songs), idList(scope.persons)}
	for i, t := range undoTables {
		// The CTE uses all three parameters, whichever of them the table needs.
		query := `WITH p AS (SELECT ?1, ?2, ?3) SELECT ` + strings.Join(t.cols, ", ") + ` FROM ` + t.name + ` WHERE ` + t.where
		err := eachRow(ctx, q, query, args, func(rows *sql.Rows) error {
			row := make([]any, len(t.cols))
			ptrs := make([]any, len(row))
			for j := range row {
				ptrs[j] = &row[j]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return err
			}
			k := rowKey{table: i, a: row[0]}
			if t.keys == 2 {
				k.b = row[1]
			}
			state[k] = row
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.name, err)
		}
	}
	return state, nil
}

func sameRow(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func idList(ids []int64) string {
	b, _ := json.Marshal(append([]int64{}, ids...))
	return string(b)
}

// UndoResult tells what an undo (or redo) did.
type UndoResult struct {
	Step  int64   `json:"step"`  // undoing this one is the redo; 0 = nothing left to redo
	Songs []int64 `json:"songs"` // changed arrangements that exist now
}

// Undo takes back a step of this user (see WithStep), all of it or nothing.
func (s *Store) Undo(ctx context.Context, id int64, user string) (*UndoResult, error) {
	st := s.undo.get(id)
	if st == nil || st.user != user {
		return nil, ErrStepNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res := &UndoResult{Songs: []int64{}}
	rec, err := s.record(WithStep(ctx, &res.Step), tx, user, st.scope)
	if err != nil {
		return nil, err
	}
	if err := revert(ctx, tx, st, rec.before); err != nil {
		if e := err.Error(); strings.Contains(e, "UNIQUE") || strings.Contains(e, "FOREIGN KEY") {
			return nil, ErrStepConflict
		}
		return nil, err
	}

	ts := now()
	for _, c := range st.changes {
		if c.key.table == tSong {
			if _, err := tx.ExecContext(ctx, `UPDATE song SET updated_at = ? WHERE id = ?`, ts, c.key.a); err != nil {
				return nil, err
			}
		}
		if c.key.table == tPerson {
			if err := logUndo(ctx, tx, "person", c.key.a.(int64), c, user); err != nil {
				return nil, err
			}
		}
	}
	var gigs []int64
	for _, c := range st.changes {
		if c.key.table == tGigs && !slices.Contains(gigs, c.key.a.(int64)) {
			gigs = append(gigs, c.key.a.(int64))
		}
	}
	if err := touchGigs(ctx, tx, gigs); err != nil {
		return nil, err
	}
	rows := map[int64]rowChange{} // changed arrangement rows
	for _, c := range st.changes {
		if c.key.table == tArrangement {
			rows[c.key.a.(int64)] = c
		}
	}
	for _, a := range st.scope.arrangements {
		c, ok := rows[a]
		if !ok {
			c = rowChange{old: []any{}, new: []any{}} // only its casts, readiness or work changed
		}
		// A new revision, so that forms still open elsewhere notice the change.
		r, err := tx.ExecContext(ctx, `UPDATE arrangement SET updated_at = ? WHERE id = ?`, ts, a)
		if err != nil {
			return nil, err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			res.Songs = append(res.Songs, a)
		} else if c.old != nil {
			continue // deleted by someone else since, and not part of the step
		}
		if err := logUndo(ctx, tx, "arrangement", a, c, user); err != nil {
			return nil, err
		}
	}
	if err := rec.commit(ctx); err != nil {
		return nil, err
	}
	s.undo.remove(id)
	return res, nil
}

func logUndo(ctx context.Context, tx *sql.Tx, entity string, id int64, c rowChange, user string) error {
	action := "update"
	if c.old == nil {
		action = "delete"
	} else if c.new == nil {
		action = "create"
	}
	return logEntity(ctx, tx, entity, id, action, user, map[string]any{"undo": true})
}

// revert puts the rows of the step back. cur: the rows as they are now.
func revert(ctx context.Context, tx *sql.Tx, st *undoStep, cur map[rowKey][]any) error {
	// First check everything: the values of the step must still be there.
	var todo []rowChange // like the step, new = the row as it is now
	castsChanged := false
	for _, c := range st.changes {
		now := cur[c.key]
		pin := c.key.table == tPins
		switch {
		case c.new == nil: // deleted by the step
			if now != nil {
				if pin {
					continue
				}
				return ErrStepConflict
			}
			if pin {
				continue
			}
		case now == nil:
			if c.old == nil || pin {
				continue // gone already; setlists are rewritten when they are saved
			}
			return ErrStepConflict
		default:
			same := true
			for i := range c.new {
				if c.old != nil && c.old[i] == c.new[i] {
					continue // not changed by the step
				}
				if now[i] != c.new[i] && !goneSince(ctx, tx, c.key.table, i, c.new[i]) {
					same = false
				}
			}
			if !same && pin {
				continue
			}
			if !same {
				return ErrStepConflict
			}
		}
		castsChanged = castsChanged || c.key.table == tCast
		todo = append(todo, rowChange{c.key, c.old, now})
	}

	each := func(from, to int, fn func(t undoTable, c rowChange) error) error {
		for i := from; i <= to; i++ {
			for _, c := range todo {
				if c.key.table == i {
					if err := fn(undoTables[i], c); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}

	// Child rows are replaced as a whole.
	err := each(tFirstChild, tPins-1, func(t undoTable, c rowChange) error {
		if c.new == nil {
			return nil
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = ? AND %s = ?`, t.name, t.cols[0], t.cols[1]), c.key.a, c.key.b)
		return err
	})
	if err != nil {
		return err
	}

	// Free the priorities first (UNIQUE), as in writeCasts.
	priorities := map[any]any{}
	if castsChanged {
		for k, row := range cur {
			if k.table == tCast {
				priorities[k.a] = row[2]
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE arrangement_cast SET priority = -id WHERE arrangement_id `+inArrangements,
			idList(st.scope.arrangements)); err != nil {
			return err
		}
	}

	if err := each(tPerson, tCast, func(t undoTable, c rowChange) error {
		if c.old == nil {
			return nil
		}
		old := append([]any{}, c.old...)
		if c.key.table == tCast {
			// The priority itself is set below, together with the casts that did not change.
			if c.new == nil || changed(st, c.key, 2) {
				priorities[c.key.a] = old[2]
			}
			old[2] = -c.key.a.(int64)
		}
		if c.new == nil {
			return insertRow(ctx, tx, t, old)
		}
		var sets []string
		var args []any
		for i := t.keys; i < len(t.cols); i++ {
			if changed(st, c.key, i) && !(c.key.table == tCast && i == 2) {
				mark := "?"
				if c.key.table == tCast && t.cols[i] == "lyrics_id" {
					mark = existingLyrics
				}
				sets, args = append(sets, t.cols[i]+" = "+mark), append(args, old[i])
			}
		}
		if len(sets) == 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE `+t.name+` SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, c.key.a)...)
		return err
	}); err != nil {
		return err
	}

	// Rows the step had added: children before parents.
	for _, table := range []int{tCast, tArrangement, tSong, tPerson} {
		if err := each(table, table, func(t undoTable, c rowChange) error {
			if c.old != nil {
				return nil
			}
			if table == tCast {
				delete(priorities, c.key.a)
			}
			return deleteAdded(ctx, tx, table, c)
		}); err != nil {
			return err
		}
	}
	if castsChanged {
		for id, p := range priorities {
			if _, err := tx.ExecContext(ctx, `UPDATE arrangement_cast SET priority = ? WHERE id = ?`, p, id); err != nil {
				return err
			}
		}
	}

	if err := each(tFirstChild, tPins-1, func(t undoTable, c rowChange) error {
		if c.old == nil {
			return nil
		}
		return insertRow(ctx, tx, t, c.old)
	}); err != nil {
		return err
	}
	return each(tPins, tPins, func(t undoTable, c rowChange) error {
		_, err := tx.ExecContext(ctx, `UPDATE setlist_entry SET cast_id = ?1 WHERE id = ?2
			AND (?1 IS NULL OR EXISTS (SELECT 1 FROM arrangement_cast WHERE id = ?1))`, c.old[1], c.key.a)
		return err
	})
}

// changed reports whether the step changed column i of a row that exists before and after it.
func changed(st *undoStep, key rowKey, i int) bool {
	for _, c := range st.changes {
		if c.key == key {
			return c.old != nil && c.new != nil && c.old[i] != c.new[i]
		}
	}
	return false
}

// goneSince: a value that vanished by itself is no conflict. The MP3 scan may replace the new entry of a file name by
// the one that already holds the file, and lyrics may be deleted in the lyrics editor.
func goneSince(ctx context.Context, tx *sql.Tx, table, col int, id any) bool {
	var target string
	switch {
	case id == nil:
		return false
	case table == tArrangement && undoTables[table].cols[col] == "audio_file_id":
		target = "media_file"
	case table == tCast && undoTables[table].cols[col] == "lyrics_id":
		target = "lyrics"
	default:
		return false
	}
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM `+target+` WHERE id = ?`, id).Scan(&n)
	return err == nil && n == 0
}

// existingLyrics is a placeholder for lyrics that may have been deleted in the lyrics editor since.
const existingLyrics = `(SELECT id FROM lyrics WHERE id = ?)`

func insertRow(ctx context.Context, tx *sql.Tx, t undoTable, row []any) error {
	marks := strings.TrimSuffix(strings.Repeat("?,", len(row)), ",")
	query := `INSERT INTO ` + t.name + `(` + strings.Join(t.cols, ", ") + `) `
	row = append([]any{}, row...)
	switch t.name {
	case "arrangement_cast": // lyrics_id is the last column
		query += `VALUES (` + strings.TrimSuffix(marks, "?") + existingLyrics + `)`
	case "arrangement_lyrics":
		query += `SELECT ` + marks + ` WHERE EXISTS (SELECT 1 FROM lyrics WHERE id = ?)`
		row = append(row, row[1])
	case "arrangement_sheet":
		query += `SELECT ` + marks + ` WHERE EXISTS (SELECT 1 FROM sheet WHERE id = ?)`
		row = append(row, row[1])
	case "recording":
		// The MP3 scan may have merged the entry of the file into another one since.
		query += `SELECT ` + marks + ` WHERE EXISTS (SELECT 1 FROM media_file WHERE id = ?)`
		row = append(row, row[1])
	case "transition":
		query += `SELECT ` + marks + ` WHERE (SELECT count(*) FROM arrangement WHERE id IN (?, ?)) = 2`
		row = append(row, row[0], row[1])
	case "gig_participant":
		query += `SELECT ` + marks + ` WHERE EXISTS (SELECT 1 FROM gig WHERE id = ?)`
		row = append(row, row[0])
	default:
		query += `VALUES (` + marks + `)`
	}
	_, err := tx.ExecContext(ctx, query, row...)
	return err
}

func deleteAdded(ctx context.Context, tx *sql.Tx, table int, c rowChange) error {
	id := c.key.a.(int64)
	switch table {
	case tCast:
		// Setlists that pinned this cast fall back to the automatic choice.
		if _, err := tx.ExecContext(ctx, `UPDATE setlist_entry SET cast_id = NULL WHERE cast_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM arrangement_cast WHERE id = ?`, id)
		return err
	case tArrangement:
		var used int
		if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT sec.setlist_id) FROM setlist_entry e
			JOIN setlist_section sec ON sec.id = e.section_id WHERE e.arrangement_id = ?`, id).Scan(&used); err != nil {
			return err
		}
		if used > 0 {
			return invalid("“{title}” is now used in {n} setlist(s) and therefore stays in the repertoire", "title", c.new[2], "n", used)
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM arrangement WHERE id = ?`, id)
		return err
	case tSong:
		return deleteOrphanSong(ctx, tx, id)
	}
	_, used, err := deletePersonTx(ctx, tx, id)
	if used {
		return invalid("“{name}” is now entered in songs, gigs or lyrics and is therefore kept", "name", c.new[1])
	}
	return err
}
