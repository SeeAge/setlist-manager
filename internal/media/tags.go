package media

import (
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/id3"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Title and artist in the app's own MP3s. The MP3 folder is only read, so its files are left out.

// ErrNoTags: only MP3s have ID3 tags.
var ErrNoTags = msg.New("only MP3s have ID3 tags")

// FileTags are the tags of a file.
type FileTags struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	id3.Tags
	Error *msg.Message `json:"error,omitempty"` // why they cannot be read
}

func isMP3(file string) bool { return strings.EqualFold(path.Ext(file), ".mp3") }

// TagNew sets a function that gives the tags for a new file by its path; nil = leave them as they are.
func (l *Library) TagNew(f func(file string) *id3.Tags) { l.tagsFor.Store(&f) }

// Tags returns the tags of all MP3s in the app.
func (l *Library) Tags() ([]FileTags, error) {
	files, err := l.OwnFiles()
	if err != nil {
		return nil, err
	}
	out := []FileTags{}
	for _, f := range files {
		if isMP3(f.Path) {
			out = append(out, l.tags(f.Path, f.Version))
		}
	}
	return out, nil
}

// TagsOf returns the tags of one file.
func (l *Library) TagsOf(file string) (FileTags, error) {
	root, name, err := l.ownFile(file)
	if err != nil {
		return FileTags{}, err
	}
	defer root.Close()
	if !isMP3(name) {
		return FileTags{}, ErrNoTags
	}
	ver, err := ownVersion(root, name)
	if err != nil {
		return FileTags{}, err
	}
	return l.tags(name, ver), nil
}

func (l *Library) tags(rel, ver string) FileTags {
	t := FileTags{Path: OwnPath(rel), Version: ver}
	f, err := l.OpenOwn(rel)
	if err == nil {
		defer f.Close()
		t.Tags, err = readTags(f)
	}
	if err != nil {
		if t.Error = msg.From(err); t.Error == nil {
			t.Error = msg.New("the file cannot be read: {error}", "error", err)
		}
	}
	return t
}

func readTags(f *os.File) (id3.Tags, error) {
	info, err := f.Stat()
	if err != nil {
		return id3.Tags{}, err
	}
	return id3.Read(f, info.Size())
}

// SetTags changes the tags of a file that has the version ver, "" = any. The file is written anew, so it is
// complete at any time.
func (l *Library) SetTags(file, ver string, tags id3.Tags) error {
	old, err := l.TagsOf(file)
	if err != nil {
		return err
	}
	if ver == "" {
		ver = old.Version
	}
	if old.Version != ver {
		return ErrChanged
	}
	if old.Error != nil {
		return old.Error
	}
	if old.Tags == tags {
		return nil
	}
	rel := DisplayPath(file)
	f, err := l.OpenOwn(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	r, size, err := replaceTags(f, tags)
	if err != nil {
		return err
	}
	if _, err := l.StoreOwn(rel, r, size, time.Time{}, ver); err != nil {
		return err
	}
	l.notify()
	return nil
}

func replaceTags(f *os.File, tags id3.Tags) (io.Reader, int64, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	r, size, err := id3.Replace(f, info.Size(), tags)
	return &closeAtEnd{r, f}, size, err
}

// closeAtEnd closes the file once it is read: Windows does not replace an open one.
type closeAtEnd struct {
	r io.Reader
	f *os.File
}

func (c *closeAtEnd) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	if err == io.EOF {
		c.f.Close()
	}
	return n, err
}

// tagUpload sets the tags of an upload that will get the name file. One whose tags cannot be read stays as it is.
func (l *Library) tagUpload(root *os.Root, tmpName, file string) error {
	tagsFor := l.tagsFor.Load()
	if tagsFor == nil || !isMP3(file) {
		return nil
	}
	tags := (*tagsFor)(OwnPath(file))
	if tags == nil {
		return nil
	}
	f, err := root.Open(tmpName)
	if err != nil {
		return err
	}
	defer f.Close()
	if old, err := readTags(f); err != nil || old == *tags {
		return nil
	}
	r, size, err := replaceTags(f, *tags)
	if err != nil {
		return nil
	}
	tmp, err := os.CreateTemp(l.own, ".upload-*")
	if err != nil {
		return err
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
		return err
	}
	return root.Rename(name, tmpName)
}

// sameRecording reports whether two files have the same content, for MP3s apart from the tags.
func sameRecording(root *os.Root, a, b string) (bool, error) {
	if same, err := sameContent(root, a, b); same || err != nil || !isMP3(b) {
		return same, err
	}
	var audio [2]*io.SectionReader
	for i, name := range []string{a, b} {
		f, err := root.Open(name)
		if err != nil {
			return false, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return false, err
		}
		start, end, err := id3.Audio(f, info.Size())
		if err != nil || start == end {
			return false, nil // cannot be told
		}
		audio[i] = io.NewSectionReader(f, start, end-start)
	}
	if audio[0].Size() != audio[1].Size() {
		return false, nil
	}
	return sameData(audio[0], audio[1])
}
