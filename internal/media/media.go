// Package media links the band's MP3s to the repertoire and serves them.
//
// The MP3s stay in the Nextcloud; the app only links them. The Nextcloud folder
// (e.g. ".../files/Musik/Repertoire") is mounted read-only as the media root.
// Nothing is copied: media_file.source_path holds the path relative to the root.
package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// AudioExt are the file types the player offers (lower case).
var AudioExt = map[string]string{
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".ogg": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac",
}

// ErrNotFound: no linked audio file with this id, or the file is gone.
var ErrNotFound = msg.New("audio file not found")

// Library is the media root and the media_file table.
type Library struct {
	db   *sql.DB
	root string

	mu   sync.Mutex // one scan at a time
	last Report
}

// Report is the result of a scan.
type Report struct {
	Root       string    `json:"root"`
	RootOK     bool      `json:"rootOk"`     // root exists and is readable
	Files      int       `json:"files"`      // audio files under the root
	Linked     int       `json:"linked"`     // audio entries linked to a file
	Missing    []string  `json:"missing"`    // names used by songs without a matching file
	NewlyFound int       `json:"newlyFound"` // linked in this scan
	Lost       int       `json:"lost"`       // were linked, file gone
	ScannedAt  time.Time `json:"scannedAt"`
	Error      string    `json:"error,omitempty"`
}

// New returns a library for root (may be "" = no MP3s configured).
func New(db *sql.DB, root string) *Library {
	return &Library{db: db, root: root}
}

// Root is the configured media folder.
func (l *Library) Root() string { return l.root }

// LastReport is the result of the last scan (zero before the first one).
func (l *Library) LastReport() Report {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last
}

// isFile reports whether m is a normal file. On Windows, files the Nextcloud client keeps online only
// ("virtual files") are reparse points, which Go reports as irregular; opening one downloads it.
func isFile(m fs.FileMode) bool { return m.Type()&^fs.ModeIrregular == 0 }

type file struct {
	rel  string // slash separated, original case
	size int64
	mod  time.Time
}

// list walks the root and returns all audio files, shallow paths first, then by name.
func (l *Library) list() ([]file, error) {
	if l.root == "" {
		return nil, msg.New("no MP3 folder set (SV_MEDIA_DIR)")
	}
	var files []file
	err := filepath.WalkDir(l.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == l.root {
				return err
			}
			return nil // unreadable subfolder: skip
		}
		if d.IsDir() {
			// Nextcloud and OS metadata folders.
			if n := d.Name(); p != l.root && (strings.HasPrefix(n, ".") || n == "@eaDir" || n == "#recycle") {
				return filepath.SkipDir
			}
			return nil
		}
		if !isFile(d.Type()) || AudioExt[strings.ToLower(filepath.Ext(p))] == "" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(l.root, p)
		if err != nil {
			return nil
		}
		files = append(files, file{rel: filepath.ToSlash(rel), size: info.Size(), mod: info.ModTime()})
		return nil
	})
	sort.Slice(files, func(i, j int) bool {
		di, dj := strings.Count(files[i].rel, "/"), strings.Count(files[j].rel, "/")
		if di != dj {
			return di < dj
		}
		return strings.ToLower(files[i].rel) < strings.ToLower(files[j].rel)
	})
	return files, err
}

// Files lists the audio files under the root (relative paths), e.g. for choosing one in the song form.
func (l *Library) Files() ([]string, error) {
	files, err := l.list()
	if err != nil {
		return nil, err
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.rel
	}
	return out, nil
}

// key normalizes a name for matching: slashes, lower case, without audio extension.
func key(name string) string {
	name = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(name, `\`, "/")))
	name = strings.TrimPrefix(name, "./")
	if ext := path.Ext(name); AudioExt[ext] != "" {
		name = strings.TrimSuffix(name, ext)
	}
	return name
}

type index struct {
	byRel  map[string]*file // relative path without extension
	byName map[string]*file // file name without extension, shallowest path wins
}

func newIndex(files []file) index {
	ix := index{byRel: map[string]*file{}, byName: map[string]*file{}}
	for i := range files {
		f := &files[i]
		k := key(f.rel)
		if _, ok := ix.byRel[k]; !ok {
			ix.byRel[k] = f
		}
		if _, ok := ix.byName[path.Base(k)]; !ok {
			ix.byName[path.Base(k)] = f
		}
	}
	return ix
}

// find matches a stored path or the old Songbase name ("Angels - Robbie Williams -1HT",
// "XMAS Songs/Hallelujah - Pentatonix -1HT"): first as a path relative to the root,
// then by file name anywhere below it (the folder nearest to the root wins).
func (ix index) find(names ...string) *file {
	for _, n := range names {
		if k := key(n); k != "" {
			if f := ix.byRel[k]; f != nil {
				return f
			}
		}
	}
	for _, n := range names {
		if k := key(n); k != "" {
			if f := ix.byName[path.Base(k)]; f != nil {
				return f
			}
		}
	}
	return nil
}

func version(f *file) string {
	return strconv.FormatInt(f.mod.Unix(), 10) + "-" + strconv.FormatInt(f.size, 10)
}

// Scan links all audio entries of media_file to the files under the root and marks entries whose
// file is gone as missing. Cheap (a few hundred files), so it runs at start, periodically and on demand.
func (l *Library) Scan(ctx context.Context) (Report, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rep, err := l.scan(ctx)
	if err != nil {
		rep.Error = err.Error()
	}
	l.last = rep
	return rep, err
}

func (l *Library) scan(ctx context.Context) (Report, error) {
	rep := Report{Root: l.root, Missing: []string{}, ScannedAt: time.Now()}
	files, err := l.list()
	if err != nil {
		return rep, err
	}
	rep.RootOK = true
	rep.Files = len(files)
	ix := newIndex(files)

	type row struct {
		id                    int64
		ref, src, status, ver string
		used                  bool
	}
	rows, err := l.db.QueryContext(ctx, `
		SELECT m.id, COALESCE(m.legacy_ref, ''), COALESCE(m.source_path, ''), m.status, COALESCE(m.etag, ''),
		       EXISTS (SELECT 1 FROM arrangement a WHERE a.audio_file_id = m.id)
		       OR EXISTS (SELECT 1 FROM recording r WHERE r.media_file_id = m.id)
		FROM media_file m WHERE m.kind = 'audio'`)
	if err != nil {
		return rep, err
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.ref, &r.src, &r.status, &r.ver, &r.used); err != nil {
			rows.Close()
			return rep, err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}

	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return rep, err
	}
	defer tx.Rollback()
	for _, r := range all {
		f := ix.find(r.src, r.ref)
		if f == nil {
			if r.status == "linked" {
				rep.Lost++
				if _, err := tx.ExecContext(ctx, `UPDATE media_file SET status = 'missing' WHERE id = ?`, r.id); err != nil {
					return rep, err
				}
			}
			if r.used {
				name := r.ref
				if name == "" {
					name = r.src
				}
				rep.Missing = append(rep.Missing, name)
			}
			continue
		}
		rep.Linked++
		ver := version(f)
		if r.status == "linked" && r.src == f.rel && r.ver == ver {
			continue
		}
		if r.status != "linked" {
			rep.NewlyFound++
		}
		mt := AudioExt[strings.ToLower(path.Ext(f.rel))]
		// Another entry may already hold this path (UNIQUE storage, source_path): merge into that one.
		_, err := tx.ExecContext(ctx, `UPDATE media_file SET status = 'linked', storage = 'nextcloud', source_path = ?,
				mime_type = ?, size_bytes = ?, etag = ?, linked_at = datetime('now') WHERE id = ?`,
			f.rel, mt, f.size, ver, r.id)
		if err != nil && strings.Contains(err.Error(), "UNIQUE") {
			err = l.mergeDuplicate(ctx, tx, r.id, f.rel)
		}
		if err != nil {
			return rep, fmt.Errorf("media_file %d: %w", r.id, err)
		}
	}
	sort.Strings(rep.Missing)
	return rep, tx.Commit()
}

// mergeDuplicate points all songs of entry id to the entry that already holds rel, so one file has one entry.
func (l *Library) mergeDuplicate(ctx context.Context, tx *sql.Tx, id int64, rel string) error {
	var keep int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM media_file WHERE storage = 'nextcloud' AND source_path = ? AND id <> ?`,
		rel, id).Scan(&keep); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET audio_file_id = ? WHERE audio_file_id = ?`, keep, id); err != nil {
		return err
	}
	// A song that has both already keeps one; the other goes with the entry.
	if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE recording SET media_file_id = ? WHERE media_file_id = ?`, keep, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE media_file SET status = 'linked' WHERE id = ?`, keep); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM media_file WHERE id = ?`, id)
	return err
}

// Audio is an open, linked audio file.
type Audio struct {
	*os.File
	Name    string // file name for Content-Disposition
	Mime    string
	ModTime time.Time
	Version string
}

// Open opens the linked audio file id. The path never leaves the root (os.Root).
func (l *Library) Open(ctx context.Context, id int64) (*Audio, error) {
	if l.root == "" {
		return nil, ErrNotFound
	}
	var rel, mt string
	err := l.db.QueryRowContext(ctx, `SELECT COALESCE(source_path, ''), COALESCE(mime_type, '') FROM media_file
		WHERE id = ? AND kind = 'audio' AND status = 'linked'`, id).Scan(&rel, &mt)
	if errors.Is(err, sql.ErrNoRows) || rel == "" {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(l.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, ErrNotFound
	}
	info, err := f.Stat()
	if err != nil || !isFile(info.Mode()) {
		f.Close()
		return nil, ErrNotFound
	}
	if mt == "" {
		mt = AudioExt[strings.ToLower(path.Ext(rel))]
	}
	if mt == "" {
		mt = mime.TypeByExtension(path.Ext(rel))
	}
	fl := file{rel: rel, size: info.Size(), mod: info.ModTime()}
	return &Audio{File: f, Name: path.Base(rel), Mime: mt, ModTime: info.ModTime(), Version: version(&fl)}, nil
}

// Run scans at start and then every interval until ctx ends, so new files in the Nextcloud show up by themselves.
func (l *Library) Run(ctx context.Context, interval time.Duration, logf func(Report, error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		rep, err := l.Scan(ctx)
		logf(rep, err)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
