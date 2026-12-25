package media

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Taking over the MP3 folder: all its files are copied into the app's own folder, the songs then use the copies
// and the band has no MP3 folder any more. The MP3 folder itself is only read.
//
// Songs may use files that are not in it any more, because they were moved or belong to the folder of another band.
// These are looked for by name in the whole music folder and copied too.
//
// The copies are made in a hidden folder first. Songs change only when every file is there, so a takeover that
// fails or is stopped leaves everything as it was; the next one goes on with the copies made so far.

const importFolder = ".import"

// ImportState tells how far taking over the MP3 folder is.
type ImportState struct {
	Running bool         `json:"running"`
	Files   int          `json:"files"`
	Copied  int          `json:"copied"`
	Bytes   int64        `json:"bytes"` // size of all files
	Done    bool         `json:"done"`  // the last one went through
	Linked  int          `json:"linked"`
	Missing []string     `json:"missing"` // names used by songs without a file, after it
	Failed  []string     `json:"failed"`  // files that could not be read
	Found   []string     `json:"found"`   // files used by songs, from elsewhere in the music folder
	Error   *msg.Message `json:"error,omitempty"`
}

type importer struct {
	ctx    context.Context // ends with Close
	cancel context.CancelFunc
	worker sync.WaitGroup

	mu    sync.Mutex
	state ImportState
}

func (i *importer) update(change func(s *ImportState)) {
	i.mu.Lock()
	defer i.mu.Unlock()
	change(&i.state)
}

// Close stops a takeover and waits for its end.
func (l *Library) Close() {
	l.importing.mu.Lock()
	l.importing.cancel()
	l.importing.mu.Unlock()
	l.importing.worker.Wait()
}

// ImportState is the state of the running or the last takeover.
func (l *Library) ImportState() ImportState {
	l.importing.mu.Lock()
	defer l.importing.mu.Unlock()
	return l.importing.state
}

// StartImport begins to take over the MP3 folder in the background. While one is running, nothing happens.
// music is the folder to look for missing files in, "" = none.
func (l *Library) StartImport(music string) error {
	root := l.Root()
	if root == "" {
		return msg.New("no MP3 folder chosen for this band")
	}
	if l.own == "" {
		return msg.New("no folder for uploaded files")
	}
	i := &l.importing
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.ctx.Err() != nil {
		return i.ctx.Err()
	}
	if i.state.Running {
		return nil
	}
	i.state = ImportState{Running: true, Missing: []string{}, Failed: []string{}, Found: []string{}}
	i.worker.Go(func() {
		rep, err := l.takeOver(i.ctx, root, music)
		if err != nil {
			slog.Error("taking over the MP3 folder failed", "dir", root, "err", err)
		}
		i.update(func(s *ImportState) {
			s.Running = false
			if err != nil {
				if s.Error = msg.From(err); s.Error == nil {
					s.Error = msg.New("the MP3s could not be taken over: {error}", "error", err)
				}
				return
			}
			s.Done, s.Linked, s.Missing = true, rep.Linked, rep.Missing
		})
	})
	return nil
}

// copyJob is a file to take over.
type copyJob struct {
	file
	from  *os.Root
	to    string // path in the app's folder
	entry int64  // the entry of a file from elsewhere in the music folder
}

func (l *Library) takeOver(ctx context.Context, root, music string) (Report, error) {
	// Songs that know only the name of their file, or whose file was moved, get their link to the folder first.
	if rep, err := l.Scan(ctx); err != nil {
		return rep, err
	}
	var hidden []string // folders that cannot be read
	files, err := walkAll(root, func(p string) { hidden = append(hidden, p) })
	if err != nil {
		return Report{}, err
	}
	if len(files) == 0 && len(hidden) == 0 { // e.g. not mounted
		return Report{}, msg.New("there are no audio files in the MP3 folder")
	}
	from, err := os.OpenRoot(root)
	if err != nil {
		return Report{}, err
	}
	defer from.Close()
	var jobs []copyJob
	for _, f := range files {
		jobs = append(jobs, copyJob{file: f, from: from, to: f.rel})
	}
	if music != "" {
		all, err := os.OpenRoot(music)
		if err != nil {
			return Report{}, err
		}
		defer all.Close()
		found, err := l.findElsewhere(ctx, music)
		if err != nil {
			return Report{}, err
		}
		for _, j := range found {
			j.from = all
			jobs = append(jobs, j)
		}
	}
	var bytes int64
	for _, j := range jobs {
		bytes += j.size
	}
	l.importing.update(func(s *ImportState) {
		s.Files, s.Bytes = len(jobs), bytes
		s.Failed = append(s.Failed, hidden...)
	})

	own, err := l.openOwn(true)
	if err != nil {
		return Report{}, err
	}
	defer own.Close()
	failed := len(hidden)
	for _, j := range jobs {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		err := copyFile(ctx, own, j)
		var unread *readError
		switch {
		case err == nil:
			l.importing.update(func(s *ImportState) {
				s.Copied++
				if j.entry != 0 {
					s.Found = append(s.Found, j.rel)
				}
			})
		case ctx.Err() != nil:
			return Report{}, ctx.Err()
		case errors.As(err, &unread): // go on, so that all such files are known at once
			failed++
			slog.Warn("MP3 not readable", "file", j.rel, "err", err)
			l.importing.update(func(s *ImportState) { s.Failed = append(s.Failed, j.rel) })
		default: // e.g. the disk is full: do not leave it like that
			return Report{}, errors.Join(err, own.RemoveAll(importFolder))
		}
	}
	if failed > 0 {
		return Report{}, msg.New("some files could not be read, so nothing was changed yet; please try again")
	}
	return l.useCopies(ctx, root, own, jobs)
}

// findElsewhere looks in the whole music folder for the files that songs use and that are missing in the MP3 folder.
// The file name must be the same. Of several, the one with the size and time known from before is taken, otherwise
// the one closest to the root.
func (l *Library) findElsewhere(ctx context.Context, music string) ([]copyJob, error) {
	rows, err := l.db.QueryContext(ctx, `
		SELECT m.id, COALESCE(m.source_path, ''), COALESCE(m.legacy_ref, ''), COALESCE(m.etag, '')
		FROM media_file m WHERE m.kind = 'audio' AND m.status = 'missing'
		  AND (EXISTS (SELECT 1 FROM arrangement a WHERE a.audio_file_id = m.id)
		       OR EXISTS (SELECT 1 FROM recording r WHERE r.media_file_id = m.id)) ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type entry struct {
		id        int64
		name, ver string
	}
	var missing []entry
	for rows.Next() {
		var e entry
		var src, ref string
		if err := rows.Scan(&e.id, &src, &ref, &e.ver); err != nil {
			return nil, err
		}
		if e.name = src; e.name == "" {
			e.name = ref
		}
		if e.name != "" && !IsOwn(e.name) { // an uploaded file that was deleted stays away
			missing = append(missing, e)
		}
	}
	if err := rows.Err(); err != nil || len(missing) == 0 {
		return nil, err
	}
	files, err := walk(music)
	if err != nil {
		return nil, err
	}
	byName := map[string][]file{}
	for _, f := range files {
		name := path.Base(key(f.rel))
		byName[name] = append(byName[name], f)
	}
	var jobs []copyJob
	for _, e := range missing {
		found := byName[path.Base(key(e.name))]
		if len(found) == 0 {
			continue
		}
		f := found[0]
		for _, other := range found {
			if version(&other) == e.ver {
				f = other
				break
			}
		}
		// It goes where the song has expected it.
		to := path.Join(path.Dir(strings.ReplaceAll(e.name, `\`, "/")), path.Base(f.rel))
		if !validPath(to) {
			to = path.Base(f.rel)
		}
		jobs = append(jobs, copyJob{file: f, to: to, entry: e.id})
	}
	return jobs, nil
}

// readError: the file in the MP3 folder cannot be read.
type readError struct{ error }

func (e *readError) Unwrap() error { return e.error }

// source reads a file until ctx ends and marks its errors.
type source struct {
	ctx context.Context
	f   *os.File
}

func (s source) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := s.f.Read(p)
	if err != nil && err != io.EOF {
		err = &readError{err}
	}
	return n, err
}

// staged is where the copy of a file lies until all are there. The files from elsewhere are kept apart, their
// place could be taken by a file of the MP3 folder.
func (j copyJob) staged() string {
	if j.entry != 0 {
		return path.Join(importFolder, "elsewhere", strconv.FormatInt(j.entry, 10)+path.Ext(j.rel))
	}
	return path.Join(importFolder, "folder", j.rel)
}

// copyFile copies a file below importFolder, unless an earlier takeover has done it.
func copyFile(ctx context.Context, own *os.Root, f copyJob) error {
	to := f.staged()
	if st, err := own.Stat(to); err == nil && st.Size() == f.size && st.ModTime().Unix() == f.mod.Unix() {
		return nil
	}
	in, err := f.from.Open(filepath.FromSlash(f.rel))
	if err != nil {
		return &readError{err}
	}
	defer in.Close()
	if err := own.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	const part = importFolder + "/.part"
	out, err := own.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, source{ctx, in})
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	if n != f.size {
		return &readError{errors.New("the file has changed while it was copied")}
	}
	// With the time of the file its version stays the same, so copies saved offline on devices stay valid.
	if err := own.Chtimes(part, time.Time{}, f.mod); err != nil {
		return err
	}
	return own.Rename(part, to)
}

// useCopies puts the copies in their place and lets the songs use them instead of the files in root.
func (l *Library) useCopies(ctx context.Context, root string, own *os.Root, jobs []copyJob) (Report, error) {
	l.mu.Lock() // no scan in between
	defer l.mu.Unlock()
	l.files.Lock()
	defer l.files.Unlock()

	there, err := walk(l.own)
	if err != nil {
		return Report{}, err
	}
	taken := map[string]string{} // lower case → name
	for _, f := range there {
		taken[strings.ToLower(f.rel)] = f.rel
	}
	places := make([]string, len(jobs))
	for i, j := range jobs {
		if places[i], err = putInPlace(own, j.staged(), j.to, taken); err != nil {
			return Report{}, err
		}
	}

	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return Report{}, err
	}
	defer tx.Rollback()
	if l.Root() != root {
		return Report{}, msg.New("another MP3 folder was chosen in the meantime")
	}
	for i, j := range jobs {
		if err := l.moveEntry(ctx, tx, j, ownPrefix+places[i]); err != nil {
			return Report{}, err
		}
	}
	if err := db.SetMediaFolder(ctx, tx, ""); err != nil {
		return Report{}, err
	}
	if err := tx.Commit(); err != nil {
		return Report{}, err
	}
	l.SetRoot("")
	if err := own.RemoveAll(importFolder); err != nil {
		slog.Warn("removing the folder of the takeover", "err", err)
	}
	rep, err := l.scan(ctx)
	if err != nil { // the takeover itself is through
		rep.Error = err.Error()
		slog.Warn("scan after taking over the MP3 folder", "err", err)
	}
	l.last = rep
	l.notify()
	return rep, nil
}

// putInPlace moves a copy out of importFolder to rel and returns its path. A different file of the app that has
// the name keeps it, the copy gets a number; the same file is not kept twice.
func putInPlace(own *os.Root, copied, rel string, taken map[string]string) (string, error) {
	ext := path.Ext(rel)
	for n := 1; ; n++ {
		place := rel
		if n > 1 {
			place = strings.TrimSuffix(rel, ext) + " (" + strconv.Itoa(n) + ")" + ext
		}
		other, ok := taken[strings.ToLower(place)]
		if !ok {
			if err := own.MkdirAll(path.Dir(place), 0o755); err != nil {
				return "", err
			}
			taken[strings.ToLower(place)] = place
			return place, own.Rename(copied, place)
		}
		if same, err := sameContent(own, copied, other); err != nil {
			return "", err
		} else if same {
			return other, nil
		}
	}
}

// moveEntry lets the entry of a file stand for place, its copy in the app.
func (l *Library) moveEntry(ctx context.Context, tx *sql.Tx, j copyJob, place string) error {
	id := j.entry
	if id == 0 {
		err := tx.QueryRowContext(ctx, `SELECT id FROM media_file WHERE kind = 'audio' AND storage = 'nextcloud' AND source_path = ?`, j.rel).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // no song uses it
		}
		if err != nil {
			return err
		}
	}
	// Open forms of the repertoire hold the old name; the new revision makes them reload.
	if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET updated_at = datetime('now') WHERE audio_file_id = ?`, id); err != nil {
		return err
	}
	var other int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM media_file WHERE storage = 'local' AND source_path = ?`, place).Scan(&other)
	if err == nil { // the same file was uploaded before
		return l.mergeDuplicate(ctx, tx, id, place)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE media_file SET storage = 'local', source_path = ?1, legacy_ref = ?1 WHERE id = ?2`, place, id)
	return err
}
