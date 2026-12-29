// Package sheets stores the sheets and notes of the keyboarder (table sheet): formatted text like the
// lyrics, but without voices and with images. They come from DOCX files uploaded in the browser and
// are edited in the app.
package sheets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/docx"
	"github.com/SeeAge/setlist-manager/internal/keys"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/richtext"
)

var (
	ErrNotFound  = msg.New("Sheet not found")
	ErrConflict  = msg.New("The sheet has been changed elsewhere in the meantime")
	ErrDuplicate = msg.New("There is already a sheet with this title")
	ErrTitle     = msg.New("Please enter a title (e.g. “Title, artist”)")
	ErrPage      = msg.New("invalid page format")
	ErrKey       = msg.New("Key not recognized (e.g. “Gm” or “Eb”)")
	ErrImage     = msg.New("Image not readable (PNG, JPEG, GIF and WebP are possible)")
	ErrDocx      = msg.New("not a readable DOCX file")
)

// Page formats: the width the view is scaled to.
const (
	Landscape = "landscape"
	Portrait  = "portrait"
)

// Song is an arrangement the sheet belongs to.
type Song struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Plays []Play `json:"plays"` // the different keys of its casts
}

// Play is a key the song is played in, with the semitones to transpose from this sheet (nil = unknown).
type Play struct {
	Key       string `json:"key"`
	Transpose *int   `json:"transpose"`
}

// Sheet is one sheet. The JSON has the same shape as the lyrics (mode = page format), so both share the editor.
type Sheet struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	HTML      string `json:"html,omitempty"`
	Page      string `json:"mode"`
	Key       string `json:"key"`   // key the sheet is written in, "" = not set
	White     bool   `json:"white"` // white background, white text turns black
	Revision  int64  `json:"revision"`
	UpdatedAt string `json:"updatedAt"`
	Songs     []Song `json:"songs"`
}

// Store reads and writes sheets.
type Store struct {
	db *sql.DB
}

// NewStore uses the app database.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// List returns all sheets without their content, sorted by title.
func (s *Store) List(ctx context.Context) ([]Sheet, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, page, COALESCE(song_key, ''), is_white, revision, updated_at FROM sheet ORDER BY title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	list := []Sheet{}
	for rows.Next() {
		var x Sheet
		if err := rows.Scan(&x.ID, &x.Title, &x.Page, &x.Key, &x.White, &x.Revision, &x.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	songs, err := s.songs(ctx, 0)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].setSongs(songs[list[i].ID])
	}
	return list, nil
}

// setSongs adds the songs and how far each of their keys is from the key of the sheet.
func (x *Sheet) setSongs(songs []Song) {
	x.Songs = append([]Song{}, songs...)
	for _, song := range x.Songs {
		for i := range song.Plays {
			if n, ok := keys.Transpose(x.Key, song.Plays[i].Key); ok {
				song.Plays[i].Transpose = &n
			}
		}
	}
}

// songs returns the arrangements per sheet id (all sheets if id is 0).
func (s *Store) songs(ctx context.Context, id int64) (map[int64][]Song, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT x.sheet_id, a.id, a.stage_title, COALESCE(c.song_key, '')
		FROM arrangement_sheet x JOIN arrangement a ON a.id = x.arrangement_id
		LEFT JOIN arrangement_cast c ON c.arrangement_id = a.id
		WHERE ? = 0 OR x.sheet_id = ?
		ORDER BY a.stage_title COLLATE NOCASE, a.id, c.priority`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Song{}
	for rows.Next() {
		var sheet int64
		var song Song
		var played string
		if err := rows.Scan(&sheet, &song.ID, &song.Title, &played); err != nil {
			return nil, err
		}
		list := out[sheet]
		if n := len(list); n == 0 || list[n-1].ID != song.ID {
			song.Plays = []Play{}
			list = append(list, song)
		}
		last := &list[len(list)-1]
		if played != "" && !slices.ContainsFunc(last.Plays, func(p Play) bool { return p.Key == played }) {
			last.Plays = append(last.Plays, Play{Key: played})
		}
		out[sheet] = list
	}
	return out, rows.Err()
}

// CountBySetlist returns the number of songs with a sheet per setlist of the editor.
func (s *Store) CountBySetlist(ctx context.Context) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT sec.setlist_id, count(*) FROM setlist_entry e
		JOIN setlist_section sec ON sec.id = e.section_id AND sec.kind IN ('set','encore')
		WHERE e.is_reserve = 0 AND EXISTS (SELECT 1 FROM arrangement_sheet x WHERE x.arrangement_id = e.arrangement_id)
		GROUP BY sec.setlist_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// Get loads one sheet.
func (s *Store) Get(ctx context.Context, id int64) (Sheet, error) {
	var x Sheet
	err := s.db.QueryRowContext(ctx, `SELECT id, title, content_html, page, COALESCE(song_key, ''), is_white, revision, updated_at FROM sheet WHERE id = ?`, id).
		Scan(&x.ID, &x.Title, &x.HTML, &x.Page, &x.Key, &x.White, &x.Revision, &x.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Sheet{}, ErrNotFound
	}
	if err != nil {
		return Sheet{}, err
	}
	songs, err := s.songs(ctx, x.ID)
	if err != nil {
		return Sheet{}, err
	}
	x.setSongs(songs[x.ID])
	return x, nil
}

// ForStage loads one sheet with its images inside the HTML, so a device keeps it as one piece for offline use.
func (s *Store) ForStage(ctx context.Context, id int64) (Sheet, error) {
	x, err := s.Get(ctx, id)
	if err != nil {
		return Sheet{}, err
	}
	src := map[string]string{}
	for _, m := range richtext.ImageRe.FindAllStringSubmatch(x.HTML, -1) {
		if _, done := src[m[1]]; done {
			continue
		}
		mime, data, err := s.Image(ctx, m[1])
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Sheet{}, err
		}
		if err == nil {
			src[m[1]] = ` src="data:` + mime + `;base64,` + base64.StdEncoding.EncodeToString(data) + `"`
		}
	}
	x.HTML = richtext.ImageRe.ReplaceAllStringFunc(x.HTML, func(tag string) string {
		return tag + src[richtext.ImageRe.FindStringSubmatch(tag)[1]]
	})
	return x, nil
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
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sheet WHERE title = ? COLLATE NOCASE AND id <> ?`, title, except).Scan(&n)
	return n > 0, err
}

func now() string { return time.Now().UTC().Format("2006-01-02 15:04:05") }

// clean checks and normalizes what the editor sends. page "" means landscape.
func (s *Store) clean(ctx context.Context, id int64, title, html, page string) (string, string, string, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return "", "", "", err
	}
	if page == "" {
		page = Landscape
	}
	if page != Landscape && page != Portrait {
		return "", "", "", ErrPage
	}
	html, err = richtext.SanitizeSheet(html)
	if err != nil {
		return "", "", "", err
	}
	taken, err := s.titleTaken(ctx, title, id)
	if err == nil && taken {
		err = ErrDuplicate
	}
	return title, html, page, err
}

// Create adds a sheet.
func (s *Store) Create(ctx context.Context, title, html, page string) (Sheet, error) {
	title, html, page, err := s.clean(ctx, 0, title, html, page)
	if err != nil {
		return Sheet{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO sheet (title, content_html, page, updated_at) VALUES (?, ?, ?, ?)`, title, html, page, now())
	if err != nil {
		return Sheet{}, err
	}
	id, _ := res.LastInsertId()
	return s.Get(ctx, id)
}

// Update saves a sheet if it is still at revision base (otherwise ErrConflict). songKey nil keeps the key.
func (s *Store) Update(ctx context.Context, id int64, title, html, page string, songKey *string, base int64) (Sheet, error) {
	title, html, page, err := s.clean(ctx, id, title, html, page)
	if err != nil {
		return Sheet{}, err
	}
	if songKey != nil {
		*songKey = strings.TrimSpace(*songKey)
		if _, ok := keys.Parse(*songKey); !ok && *songKey != "" {
			return Sheet{}, ErrKey
		}
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE sheet SET title = ?, content_html = ?, page = ?, song_key = NULLIF(COALESCE(?, song_key), ''),
			revision = revision + 1, updated_at = ?
		WHERE id = ? AND revision = ?`, title, html, page, songKey, now(), id, base)
	if err != nil {
		return Sheet{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Get(ctx, id); err != nil {
			return Sheet{}, err
		}
		return Sheet{}, ErrConflict
	}
	return s.Get(ctx, id)
}

// SetWhite chooses the white or the black background of one sheet, or of all sheets if id is 0. The content
// and its revision stay, so a sheet open in an editor does not get a conflict.
func (s *Store) SetWhite(ctx context.Context, id int64, white bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sheet SET is_white = ? WHERE ? = 0 OR id = ?`, white, id, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 && id != 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes a sheet; arrangements lose the link (ON DELETE CASCADE).
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sheet WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetSongs links the sheet to exactly these arrangements. They keep their other sheets (other keys).
func (s *Store) SetSongs(ctx context.Context, id int64, arrangements []int64) (Sheet, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Sheet{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Sheet{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM arrangement_sheet WHERE sheet_id = ?`, id); err != nil {
		return Sheet{}, err
	}
	for _, a := range arrangements {
		if err := link(ctx, tx, id, a); err != nil {
			return Sheet{}, err
		}
	}
	if err := fillKey(ctx, tx, id); err != nil {
		return Sheet{}, err
	}
	if err := tx.Commit(); err != nil {
		return Sheet{}, err
	}
	return s.Get(ctx, id)
}

func link(ctx context.Context, tx *sql.Tx, sheet, arrangement int64) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO arrangement_sheet (arrangement_id, sheet_id)
		SELECT id, ? FROM arrangement WHERE id = ?`, sheet, arrangement)
	return err
}

// fillKey sets the key of a sheet without one if its songs are only played in a single key. ANNAHME: the
// sheet is written in that key. With several keys nobody but the band knows which one it is.
func fillKey(ctx context.Context, tx *sql.Tx, id int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT c.song_key FROM arrangement_sheet x JOIN arrangement_cast c ON c.arrangement_id = x.arrangement_id
		WHERE x.sheet_id = ? AND COALESCE(c.song_key, '') <> ''`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	name, only := "", keys.Key{}
	for rows.Next() {
		var played string
		if err := rows.Scan(&played); err != nil {
			return err
		}
		k, ok := keys.Parse(played)
		if !ok || name != "" && k != only {
			return nil
		}
		name, only = played, k
	}
	if err := rows.Err(); err != nil || name == "" {
		return err
	}
	rows.Close()
	_, err = tx.ExecContext(ctx, `UPDATE sheet SET song_key = ? WHERE id = ? AND song_key IS NULL`, name, id)
	return err
}

// ---------------------------------------------------------------- Images

// AddImage stores an image and returns its hash. The same image is stored once.
func (s *Store) AddImage(ctx context.Context, data []byte) (string, error) {
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return "", ErrImage
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	_, err := s.db.ExecContext(ctx, `INSERT INTO sheet_image (hash, mime_type, data) VALUES (?, ?, ?) ON CONFLICT(hash) DO NOTHING`, hash, mime, data)
	return hash, err
}

// Image loads an image by its hash.
func (s *Store) Image(ctx context.Context, hash string) (mime string, data []byte, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT mime_type, data FROM sheet_image WHERE hash = ?`, hash).Scan(&mime, &data)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return mime, data, err
}

// PruneImages deletes images no sheet uses. Only for the start of the server: while somebody edits,
// "undo" may bring a removed image back.
func (s *Store) PruneImages(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sheet_image
		WHERE NOT EXISTS (SELECT 1 FROM sheet WHERE instr(content_html, sheet_image.hash) > 0)`)
	return err
}

// ---------------------------------------------------------------- Import

// ImportResult says what happened to one DOCX file.
type ImportResult struct {
	ID       int64          `json:"id"`
	Title    string         `json:"title"`
	Existing bool           `json:"existing"` // there was a sheet with this title; it is not overwritten
	Notes    []*msg.Message `json:"notes"`    // what could not be taken over as it was
}

// ImportDocx adds the DOCX file as a sheet named like the file. Existing sheets are never overwritten.
func (s *Store) ImportDocx(ctx context.Context, fileName string, data []byte) (ImportResult, error) {
	title, err := cleanTitle(strings.TrimSpace(docxExt.ReplaceAllString(fileName, "")))
	if err != nil {
		return ImportResult{}, err
	}
	res := ImportResult{Title: title, Notes: []*msg.Message{}}
	if res.Existing, err = s.titleTaken(ctx, title, 0); err != nil || res.Existing {
		return res, err
	}
	doc, err := docx.ConvertSheet(data)
	if err != nil {
		return res, errors.Join(ErrDocx, err)
	}
	for _, img := range doc.Images {
		if _, err := s.AddImage(ctx, img); err != nil {
			return res, err
		}
	}
	page := Portrait
	if doc.Landscape {
		page = Landscape
	}
	x, err := s.Create(ctx, title, richtext.Render(doc.Paras), page)
	if err != nil {
		return res, err
	}
	res.ID = x.ID
	res.Notes = append(res.Notes, doc.Notes...)
	return res, nil
}

var docxExt = regexp.MustCompile(`(?i)\.docx$`)

var notAlnum = regexp.MustCompile(`[^\p{L}\p{N}]+`)

// key makes titles comparable: "What's Up, 4 Non Blondes" and "Whats up - 4 Non Blondes" are the same.
func key(parts ...string) string {
	return notAlnum.ReplaceAllString(strings.ToLower(strings.Join(parts, "")), "")
}

// Link links these sheets (just imported) to the arrangements without a sheet that fit by name:
// first the title of the arrangement ("Angels (Akustik)", also with artist or like its lyrics), then the
// work ("Angels"), so all its arrangements get the sheet. "Titel, Interpret", "Interpret - Titel" and the
// title alone count, the latter only if the title belongs to a single work. Returns the number linked.
func (s *Store) Link(ctx context.Context, ids []int64) (int, error) {
	list, err := s.List(ctx)
	if err != nil {
		return 0, err
	}
	wanted := map[int64]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	byKey := map[string]int64{}
	for _, x := range list {
		if wanted[x.ID] {
			byKey[key(x.Title)] = x.ID
		}
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.song_id, a.stage_title, s.title, COALESCE(s.artist, ''), COALESCE(l.title, m.legacy_ref, ''),
			EXISTS (SELECT 1 FROM arrangement_sheet x WHERE x.arrangement_id = a.id)
		FROM arrangement a JOIN song s ON s.id = a.song_id
		LEFT JOIN lyrics l ON l.id = (SELECT lyrics_id FROM arrangement_lyrics WHERE arrangement_id = a.id ORDER BY position, lyrics_id LIMIT 1)
		LEFT JOIN media_file m ON m.id = a.lyrics_file_id
		WHERE s.kind IN ('song', 'medley')`)
	if err != nil {
		return 0, err
	}
	type arrangement struct {
		id, song                     int64
		stage, title, artist, lyrics string
		linked                       bool
	}
	var arrs []arrangement
	works := map[string]map[int64]bool{}
	for rows.Next() {
		var a arrangement
		if err := rows.Scan(&a.id, &a.song, &a.stage, &a.title, &a.artist, &a.lyrics, &a.linked); err != nil {
			rows.Close()
			return 0, err
		}
		arrs = append(arrs, a)
		k := key(a.title)
		if works[k] == nil {
			works[k] = map[int64]bool{}
		}
		works[k][a.song] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, a := range arrs {
		if a.linked {
			continue
		}
		keys := []string{key(a.stage, a.artist), key(a.artist, a.stage), key(docxExt.ReplaceAllString(a.lyrics, ""))}
		if key(a.stage) != key(a.title) || len(works[key(a.title)]) == 1 {
			keys = append(keys, key(a.stage))
		}
		keys = append(keys, key(a.title, a.artist), key(a.artist, a.title))
		if len(works[key(a.title)]) == 1 {
			keys = append(keys, key(a.title))
		}
		for _, k := range keys {
			if id := byKey[k]; k != "" && id > 0 {
				if err := link(ctx, tx, id, a.id); err != nil {
					return 0, err
				}
				n++
				break
			}
		}
	}
	for _, id := range byKey {
		if err := fillKey(ctx, tx, id); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit()
}
