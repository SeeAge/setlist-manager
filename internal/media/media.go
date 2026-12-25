// Package media links the band's MP3s to the repertoire and serves them.
//
// There are two places, both optional: the MP3 folder of the band (e.g. in a Nextcloud, mounted read-only),
// whose files are only linked, and the app's own folder for files uploaded in the app (own.go).
// media_file.source_path holds the path relative to the MP3 folder, for uploaded files with ownPrefix.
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
	"sync/atomic"
	"time"

	"github.com/SeeAge/setlist-manager/internal/id3"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// AudioExt are the file types the player offers (lower case).
var AudioExt = map[string]string{
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".ogg": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac",
}

// ErrNotFound: no linked audio file with this id, or the file is gone.
var ErrNotFound = msg.New("audio file not found")

// Library is the MP3 folder, the folder of the uploaded files and the media_file table.
type Library struct {
	db   *sql.DB
	root atomic.Pointer[string] // MP3 folder, only read
	own  string                 // uploaded files

	files sync.Mutex // one change in own at a time

	changed atomic.Pointer[func()]                      // see OnChange
	tagsFor atomic.Pointer[func(file string) *id3.Tags] // see TagNew

	importing importer // taking over the MP3 folder, see import.go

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

// New returns a library for the MP3 folder root (may be "" = none) and the folder own for uploaded files
// (made with the first upload; "" = no uploads).
func New(db *sql.DB, root, own string) *Library {
	l := &Library{db: db, own: own}
	l.importing.ctx, l.importing.cancel = context.WithCancel(context.Background())
	l.SetRoot(root)
	return l
}

// CanUpload reports whether there is a place for uploaded files.
func (l *Library) CanUpload() bool { return l.own != "" }

// Root is the MP3 folder, "" = none.
func (l *Library) Root() string { return *l.root.Load() }

// SetRoot changes the MP3 folder. The next scan links the files in it.
func (l *Library) SetRoot(root string) { l.root.Store(&root) }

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

// list returns the files of the MP3 folder and the uploaded ones. rootErr: the MP3 folder is not readable,
// then only the uploaded files are listed.
func (l *Library) list(root string) (files []file, rootErr, err error) {
	if root == "" {
		rootErr = msg.New("no MP3 folder chosen for this band")
	} else {
		files, rootErr = walk(root)
	}
	if l.own == "" {
		return files, rootErr, nil
	}
	own, err := walk(l.own)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, rootErr, err
	}
	for _, f := range own {
		f.rel = ownPrefix + f.rel
		files = append(files, f)
	}
	return files, rootErr, nil
}

// SkipFolder reports the metadata folders of Nextcloud and operating systems.
func SkipFolder(name string) bool {
	return strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle"
}

// IsAudio reports whether d is a file the player offers.
func IsAudio(d fs.DirEntry) bool {
	return isFile(d.Type()) && AudioExt[strings.ToLower(filepath.Ext(d.Name()))] != ""
}

// walk returns all audio files below root, shallow paths first, then by name.
func walk(root string) ([]file, error) { return walkAll(root, func(string) {}) }

// walkAll is walk that reports what it had to leave out.
func walkAll(root string, unread func(rel string)) ([]file, error) {
	var files []file
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			if rel, err := filepath.Rel(root, p); err == nil {
				unread(filepath.ToSlash(rel))
			}
			return nil // unreadable subfolder: skip
		}
		if d.IsDir() {
			if p != root && SkipFolder(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !IsAudio(d) {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			unread(filepath.ToSlash(rel))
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

// Files lists the audio files (relative paths, uploaded ones with ownPrefix) for choosing one.
func (l *Library) Files() ([]string, error) {
	files, rootErr, err := l.list(l.Root())
	if err == nil && l.own == "" {
		err = rootErr // otherwise uploaded files can be used without the MP3 folder
	}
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
	byPath map[string]*file // relative path with extension
	byRel  map[string]*file // relative path without extension
	byName map[string]*file // file name without extension, shallowest path wins
}

func newIndex(files []file) index {
	ix := index{byPath: map[string]*file{}, byRel: map[string]*file{}, byName: map[string]*file{}}
	for i := range files {
		f := &files[i]
		if p := strings.ToLower(f.rel); ix.byPath[p] == nil {
			ix.byPath[p] = f
		}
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
// then by file name anywhere below it (the folder nearest to the root wins, uploaded files come last).
// An uploaded file is only found by its own path: deleted, no other one takes its place.
func (ix index) find(names ...string) *file {
	for _, n := range names {
		if f := ix.byPath[strings.ToLower(n)]; f != nil { // "Angels.mp3" next to "Angels.wav"
			return f
		}
	}
	for _, n := range names {
		if k := key(n); k != "" {
			if f := ix.byRel[k]; f != nil {
				return f
			}
		}
	}
	for _, n := range names {
		if k := key(n); k != "" && !IsOwn(n) {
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
	root := l.Root()
	rep := Report{Root: root, Missing: []string{}, ScannedAt: time.Now()}
	files, rootErr, err := l.list(root)
	if err != nil {
		return rep, err
	}
	if rootErr != nil && l.own == "" {
		return rep, rootErr
	}
	rootNeeded := false // songs use files of the MP3 folder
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
		if rootErr != nil && f == nil && r.src != "" && !IsOwn(r.src) {
			rootNeeded = rootNeeded || r.used
			continue // the folder is away, not the file: keep the link
		}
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
				rep.Missing = append(rep.Missing, DisplayPath(name))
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
		_, err := tx.ExecContext(ctx, `UPDATE media_file SET status = 'linked', storage = ?, source_path = ?,
				mime_type = ?, size_bytes = ?, etag = ?, linked_at = datetime('now') WHERE id = ?`,
			storage(f.rel), f.rel, mt, f.size, ver, r.id)
		if err != nil && strings.Contains(err.Error(), "UNIQUE") {
			err = l.mergeDuplicate(ctx, tx, r.id, f.rel)
		}
		if err != nil {
			return rep, fmt.Errorf("media_file %d: %w", r.id, err)
		}
	}
	sort.Strings(rep.Missing)
	if err := tx.Commit(); err != nil {
		return rep, err
	}
	// Without a Nextcloud there need not be an MP3 folder.
	if rootErr != nil && (rootNeeded || root != "" && !errors.Is(rootErr, fs.ErrNotExist)) {
		return rep, rootErr
	}
	rep.RootOK = true
	return rep, nil
}

// storage is the value of media_file.storage for a file: 'nextcloud' stands for the MP3 folder.
func storage(rel string) string {
	if IsOwn(rel) {
		return "local"
	}
	return "nextcloud"
}

// mergeDuplicate points all songs of entry id to the entry that already holds rel, so one file has one entry.
func (l *Library) mergeDuplicate(ctx context.Context, tx *sql.Tx, id int64, rel string) error {
	var keep int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM media_file WHERE storage = ? AND source_path = ? AND id <> ?`,
		storage(rel), rel, id).Scan(&keep); err != nil {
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

// Open opens the linked audio file id. The path never leaves its folder (os.Root).
func (l *Library) Open(ctx context.Context, id int64) (*Audio, error) {
	var rel, mt string
	err := l.db.QueryRowContext(ctx, `SELECT COALESCE(source_path, ''), COALESCE(mime_type, '') FROM media_file
		WHERE id = ? AND kind = 'audio' AND status = 'linked'`, id).Scan(&rel, &mt)
	if errors.Is(err, sql.ErrNoRows) || rel == "" {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	dir := l.Root()
	if IsOwn(rel) {
		dir, rel = l.own, DisplayPath(rel)
	}
	if dir == "" {
		return nil, ErrNotFound
	}
	root, err := os.OpenRoot(dir)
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
