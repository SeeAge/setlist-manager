// Package lyrics stores the formatted lyrics in the database (table lyrics) and imports
// the old DOCX files once. Lyrics are edited in the app, also on a
// tablet; the DOCX files are only the import source.
package lyrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/docx"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/richtext"
)

var (
	ErrNotFound  = msg.New("Lyrics not found")
	ErrConflict  = msg.New("The lyrics have been changed elsewhere in the meantime")
	ErrDuplicate = msg.New("There are already lyrics with this title")
	ErrTitle     = msg.New("Please enter a title (e.g. “Title, artist”)")
)

// Song is an arrangement the lyrics belong to.
type Song struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// Lyrics is one text. Title is what the setlists refer to ("Titel, Interpret", like the old file names).
type Lyrics struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	HTML      string `json:"html,omitempty"`
	Mode      string `json:"mode"` // color convention: voices or persons
	Revision  int64  `json:"revision"`
	UpdatedAt string `json:"updatedAt"`
	Songs     []Song `json:"songs"`
}

// Store reads and writes lyrics.
type Store struct {
	db *sql.DB
}

// NewStore uses the app database.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// List returns all lyrics without their text, sorted by title.
func (s *Store) List(ctx context.Context) ([]Lyrics, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, revision, updated_at FROM lyrics ORDER BY title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	list := []Lyrics{}
	index := map[int64]int{}
	for rows.Next() {
		var l Lyrics
		if err := rows.Scan(&l.ID, &l.Title, &l.Revision, &l.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		l.Songs = []Song{}
		index[l.ID] = len(list)
		list = append(list, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	songs, err := s.songs(ctx, 0)
	if err != nil {
		return nil, err
	}
	for id, ss := range songs {
		if i, ok := index[id]; ok {
			list[i].Songs = ss
		}
	}
	return list, nil
}

// songs returns the arrangements per lyrics id (all lyrics if id is 0).
func (s *Store) songs(ctx context.Context, id int64) (map[int64][]Song, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT x.lyrics_id, a.id, a.stage_title FROM arrangement_lyrics x JOIN arrangement a ON a.id = x.arrangement_id
		WHERE ? = 0 OR x.lyrics_id = ?
		ORDER BY a.stage_title COLLATE NOCASE`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Song{}
	for rows.Next() {
		var lid int64
		var song Song
		if err := rows.Scan(&lid, &song.ID, &song.Title); err != nil {
			return nil, err
		}
		out[lid] = append(out[lid], song)
	}
	return out, rows.Err()
}

func (s *Store) get(ctx context.Context, where string, arg any) (Lyrics, error) {
	var l Lyrics
	err := s.db.QueryRowContext(ctx, `SELECT id, title, content_html, color_mode, revision, updated_at FROM lyrics WHERE `+where, arg).
		Scan(&l.ID, &l.Title, &l.HTML, &l.Mode, &l.Revision, &l.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Lyrics{}, ErrNotFound
	}
	if err != nil {
		return Lyrics{}, err
	}
	songs, err := s.songs(ctx, l.ID)
	if err != nil {
		return Lyrics{}, err
	}
	l.Songs = songs[l.ID]
	if l.Songs == nil {
		l.Songs = []Song{}
	}
	return l, nil
}

// Get loads one text.
func (s *Store) Get(ctx context.Context, id int64) (Lyrics, error) { return s.get(ctx, "id = ?", id) }

// ByTitle loads the text with this title (case-insensitive), as the stage view asks for it.
func (s *Store) ByTitle(ctx context.Context, title string) (Lyrics, error) {
	return s.get(ctx, "title = ? COLLATE NOCASE ORDER BY id LIMIT 1", strings.TrimSpace(title))
}

// Titles returns all titles in lower case (to check setlists for missing lyrics).
func (s *Store) Titles(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT title FROM lyrics`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	titles := map[string]bool{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		titles[strings.ToLower(t)] = true // not lower() in SQL: SQLite leaves "Ä" as it is
	}
	return titles, rows.Err()
}

func cleanTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" || len(title) > 200 || strings.ContainsAny(title, `/\`) {
		return "", ErrTitle
	}
	return title, nil
}

func (s *Store) titleTaken(ctx context.Context, title string, except int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM lyrics WHERE title = ? COLLATE NOCASE AND id <> ?`, title, except).Scan(&n)
	return n > 0, err
}

func now() string { return time.Now().UTC().Format("2006-01-02 15:04:05") }

// Create adds a text. html is cleaned with richtext.Sanitize; mode "" means voices.
func (s *Store) Create(ctx context.Context, title, html, mode string) (Lyrics, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return Lyrics{}, err
	}
	if mode == "" {
		mode = ModeVoices
	}
	if !validMode(mode) {
		return Lyrics{}, ErrColor
	}
	clean, err := richtext.Sanitize(html)
	if err != nil {
		return Lyrics{}, err
	}
	if taken, err := s.titleTaken(ctx, title, 0); err != nil || taken {
		if err == nil {
			err = ErrDuplicate
		}
		return Lyrics{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO lyrics (title, content_html, color_mode, updated_at) VALUES (?, ?, ?, ?)`, title, clean, mode, now())
	if err != nil {
		return Lyrics{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(ctx, id)
}

// Update saves a text if it is still at revision base (otherwise ErrConflict).
// mode "" keeps the color convention of the text.
func (s *Store) Update(ctx context.Context, id int64, title, html, mode string, base int64) (Lyrics, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return Lyrics{}, err
	}
	if mode != "" && !validMode(mode) {
		return Lyrics{}, ErrColor
	}
	clean, err := richtext.Sanitize(html)
	if err != nil {
		return Lyrics{}, err
	}
	if taken, err := s.titleTaken(ctx, title, id); err != nil || taken {
		if err == nil {
			err = ErrDuplicate
		}
		return Lyrics{}, err
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE lyrics SET title = ?, content_html = ?, color_mode = COALESCE(NULLIF(?, ''), color_mode),
		       revision = revision + 1, updated_at = ?
		WHERE id = ? AND revision = ?`, title, clean, mode, now(), id, base)
	if err != nil {
		return Lyrics{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Get(ctx, id); err != nil {
			return Lyrics{}, err
		}
		return Lyrics{}, ErrConflict
	}
	return s.Get(ctx, id)
}

// Delete removes a text; arrangements lose the link (ON DELETE CASCADE).
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM lyrics WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetSongs links the text to exactly these arrangements (which may have other texts as well).
func (s *Store) SetSongs(ctx context.Context, id int64, arrangements []int64) (Lyrics, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Lyrics{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Lyrics{}, err
	}
	defer tx.Rollback()
	keep, _ := json.Marshal(append([]int64{}, arrangements...))
	if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement_lyrics WHERE lyrics_id = ?
		AND arrangement_id NOT IN (SELECT value FROM json_each(?))`, id, string(keep)); err != nil {
		return Lyrics{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE arrangement_cast SET lyrics_id = NULL WHERE lyrics_id = ?
		AND arrangement_id NOT IN (SELECT value FROM json_each(?))`, id, string(keep)); err != nil {
		return Lyrics{}, err
	}
	// New ones go last, so that the first text of a song stays the one that applies until somebody chooses.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO arrangement_lyrics (arrangement_id, lyrics_id, position)
		SELECT id, ?, 1 + COALESCE((SELECT max(position) FROM arrangement_lyrics WHERE arrangement_id = arrangement.id), 0)
		FROM arrangement WHERE id IN (SELECT value FROM json_each(?))`, id, string(keep)); err != nil {
		return Lyrics{}, err
	}
	if err := tx.Commit(); err != nil {
		return Lyrics{}, err
	}
	return s.Get(ctx, id)
}

// ImportReport says what an import did.
type ImportReport struct {
	Imported int      `json:"imported"`
	Existing int      `json:"existing"`
	Linked   int      `json:"linked"`
	Failed   []string `json:"failed"`
}

// ImportDocx reads every "<Titel, Interpret>.docx" in dir that is not yet in the database,
// then links arrangements to their text via the old lyrics file name from the Songbase.
// Existing texts are never overwritten, so the import can be repeated safely.
func (s *Store) ImportDocx(ctx context.Context, dir string) (ImportReport, error) {
	report := ImportReport{Failed: []string{}}
	files, err := filepath.Glob(filepath.Join(dir, "*.docx"))
	if err != nil {
		return report, err
	}
	sort.Strings(files)
	titles, err := s.Titles(ctx)
	if err != nil {
		return report, err
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
		if strings.HasPrefix(name, "~$") { // Word lock files
			continue
		}
		title, err := cleanTitle(name)
		if err != nil {
			report.Failed = append(report.Failed, name)
			continue
		}
		if titles[strings.ToLower(title)] {
			report.Existing++
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			report.Failed = append(report.Failed, name)
			continue
		}
		html, err := docx.ConvertBytes(data)
		if err != nil {
			report.Failed = append(report.Failed, name)
			continue
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO lyrics (title, content_html, updated_at) VALUES (?, ?, ?)`, title, html, now()); err != nil {
			return report, err
		}
		titles[strings.ToLower(title)] = true
		report.Imported++
	}
	report.Linked, err = s.LinkByFileName(ctx)
	return report, err
}

// LinkByFileName links arrangements without a text to the text named like their old
// lyrics file (media_file.legacy_ref, "Titel, Interpret.docx"). Returns the number linked.
func (s *Store) LinkByFileName(ctx context.Context) (int, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO arrangement_lyrics (arrangement_id, lyrics_id)
		SELECT a.id, min(l.id) FROM arrangement a
		JOIN media_file m ON m.id = a.lyrics_file_id
		JOIN lyrics l ON lower(l.title) = lower(CASE WHEN lower(m.legacy_ref) LIKE '%.docx'
		                                             THEN substr(m.legacy_ref, 1, length(m.legacy_ref) - 5)
		                                             ELSE m.legacy_ref END)
		WHERE NOT EXISTS (SELECT 1 FROM arrangement_lyrics x WHERE x.arrangement_id = a.id)
		GROUP BY a.id`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
