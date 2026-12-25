package media

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// What package cloud needs to keep the app's own folder in step with a Nextcloud. Paths are relative to the
// folder, without ownPrefix. Every change names the version it is made for, so what people do in the app
// meanwhile is never overwritten.

// ErrChanged: the file is not the one the change was made for.
var ErrChanged = msg.New("the file was changed in the meantime")

// OwnFile is a file in the app's own folder.
type OwnFile struct {
	Path, Version string
	Size          int64
	Mod           time.Time
}

// OwnPath is the path of a file in the app's own folder as used everywhere else.
func OwnPath(rel string) string { return ownPrefix + rel }

// OnChange sets a function that is called after people have changed the app's own files.
func (l *Library) OnChange(f func()) { l.changed.Store(&f) }

func (l *Library) notify() {
	if f := l.changed.Load(); f != nil {
		(*f)()
	}
}

// OwnFiles lists the app's own files. A folder that cannot be read completely is an error.
func (l *Library) OwnFiles() ([]OwnFile, error) {
	var unread string
	files, err := walkAll(l.own, func(p string) { unread = p })
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // made with the first file
	}
	if err == nil && unread != "" {
		err = errors.New("not readable: " + unread)
	}
	if err != nil {
		return nil, err
	}
	var out []OwnFile
	for _, f := range files {
		if validPath(f.rel) {
			out = append(out, OwnFile{f.rel, version(&f), f.size, f.mod})
		}
	}
	return out, nil
}

// OpenOwn opens a file for reading.
func (l *Library) OpenOwn(rel string) (*os.File, error) {
	root, err := l.openOwn(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.FromSlash(rel))
}

func ownVersion(root *os.Root, rel string) (string, error) {
	st, err := root.Stat(filepath.FromSlash(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return version(&file{size: st.Size(), mod: st.ModTime()}), nil
}

// usable reports whether a file can have this path on all systems.
func usable(rel string) bool {
	if !validPath(rel) {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if forbiddenRE.MatchString(part) || reservedRE.MatchString(part) || strings.TrimRight(part, ". ") != part {
			return false
		}
	}
	return true
}

// StoreOwn writes a file. old is the version it replaces, "" = it must be new. It returns the new version.
func (l *Library) StoreOwn(rel string, r io.Reader, size int64, mod time.Time, old string) (string, error) {
	if !usable(rel) {
		return "", ErrInvalid
	}
	root, err := l.openOwn(true)
	if err != nil {
		return "", err
	}
	defer root.Close()
	tmp, err := os.CreateTemp(l.own, ".sync-*")
	if err != nil {
		return "", err
	}
	name := filepath.Base(tmp.Name())
	defer root.Remove(name)
	n, err := io.Copy(tmp, r)
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return "", err
	}
	if !mod.IsZero() {
		if err := root.Chtimes(name, time.Time{}, mod); err != nil {
			return "", err
		}
	}
	l.files.Lock()
	defer l.files.Unlock()
	if now, err := ownVersion(root, rel); err != nil {
		return "", err
	} else if now != old {
		return "", ErrChanged
	}
	if err := root.MkdirAll(filepath.FromSlash(path.Dir(rel)), 0o755); err != nil {
		return "", err
	}
	if err := root.Rename(name, filepath.FromSlash(rel)); err != nil {
		return "", inUse(err)
	}
	return ownVersion(root, rel)
}

// MoveOwn renames the file from, which must have the version ver.
func (l *Library) MoveOwn(from, to, ver string) error {
	if !usable(to) {
		return ErrInvalid
	}
	return l.changeOwn(from, ver, func(root *os.Root) error {
		if now, err := ownVersion(root, to); err != nil {
			return err
		} else if now != "" && !strings.EqualFold(from, to) {
			return ErrChanged
		}
		if err := root.MkdirAll(filepath.FromSlash(path.Dir(to)), 0o755); err != nil {
			return err
		}
		return inUse(root.Rename(filepath.FromSlash(from), filepath.FromSlash(to)))
	})
}

// RemoveOwn deletes the file, which must have the version ver.
func (l *Library) RemoveOwn(rel, ver string) error {
	return l.changeOwn(rel, ver, func(root *os.Root) error { return inUse(root.Remove(filepath.FromSlash(rel))) })
}

func (l *Library) changeOwn(rel, ver string, change func(root *os.Root) error) error {
	root, err := l.openOwn(false)
	if err != nil {
		return err
	}
	defer root.Close()
	l.files.Lock()
	defer l.files.Unlock()
	if now, err := ownVersion(root, rel); err != nil {
		return err
	} else if now != ver {
		return ErrChanged
	}
	return change(root)
}

// SameAsOwn reports whether r has the content of the file.
func (l *Library) SameAsOwn(rel string, r io.Reader) (bool, error) {
	f, err := l.OpenOwn(rel)
	if err != nil {
		return false, err
	}
	defer f.Close()
	return sameData(f, r)
}

func sameData(a, b io.Reader) (bool, error) {
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, errA := io.ReadFull(a, bufA)
		nb, errB := io.ReadFull(b, bufB)
		for _, err := range []error{errA, errB} {
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return false, err
			}
		}
		if !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		if errA != nil || errB != nil {
			return (errA != nil) == (errB != nil), nil
		}
	}
}

const syncState = ".sync.json"

// SyncState returns what SaveSyncState has stored, nil if nothing.
func (l *Library) SyncState() ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(l.own, syncState))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// SaveSyncState stores the state of the last sync next to the files; nil removes it.
func (l *Library) SaveSyncState(data []byte) error {
	name := filepath.Join(l.own, syncState)
	if data == nil {
		if err := os.Remove(name); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(l.own, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(name+".new", data, 0o644); err != nil {
		return err
	}
	return os.Rename(name+".new", name)
}
