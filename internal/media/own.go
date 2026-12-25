package media

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// The files of the app lie in a folder of its own: uploads directly in it, files taken over from the MP3 folder
// (import.go) in the same subfolders as there. Next to the paths below the MP3 folder
// they are told apart by this prefix, in media_file.source_path as well as in the API. The colon keeps it from
// being a folder of the MP3 folder.
const ownPrefix = "app:/"

const maxFileName = 180 // bytes without extension, well below the limit of common file systems

var (
	// ErrInvalid: the file or its name cannot be used.
	ErrInvalid = errors.New("invalid file")
	// ErrNotOwn: only files uploaded in the app can be changed, the MP3 folder is only read.
	ErrNotOwn = msg.New("only files uploaded in the app can be changed")
	// ErrExists: another file has that name.
	ErrExists = msg.New("there is already a file with this name")
)

// IsOwn reports whether file is one uploaded in the app.
func IsOwn(file string) bool { return strings.HasPrefix(file, ownPrefix) }

// DisplayPath is file as shown to the user.
func DisplayPath(file string) string { return strings.TrimPrefix(file, ownPrefix) }

var (
	forbiddenRE = regexp.MustCompile(`[<>:"|?*\x00-\x1f\x7f]`)
	reservedRE  = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\.|$)`) // device names of Windows
)

// cleanStem makes a file name without extension that works on all systems; "" if nothing is left of it.
func cleanStem(s string) string {
	s = forbiddenRE.ReplaceAllString(strings.ToValidUTF8(s, ""), "_")
	s = strings.TrimLeft(strings.TrimFunc(s, unicode.IsSpace), ". ")
	for len(s) > maxFileName {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	s = strings.TrimRight(s, ". ")
	if reservedRE.MatchString(s) {
		s = "_" + s
	}
	return s
}

// openOwn opens the folder of the uploaded files; create makes it if needed.
func (l *Library) openOwn(create bool) (*os.Root, error) {
	if l.own == "" {
		return nil, msg.New("no folder for uploaded files")
	}
	if create {
		if err := os.MkdirAll(l.own, 0o755); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(l.own)
}

// taken returns the uploaded file that name would be mixed up with: upper/lower case and extension do not count.
func (l *Library) taken(name string) (string, error) {
	files, err := walk(l.own)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if key(f.rel) == key(name) {
			return f.rel, nil
		}
	}
	return "", nil
}

// Upload stores a new file and returns its path. If the name is taken by another file, a number is added;
// uploading the same file again gives the one that is there.
func (l *Library) Upload(name string, r io.Reader) (string, error) {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	ext := strings.ToLower(path.Ext(name))
	stem := cleanStem(name[:len(name)-len(path.Ext(name))])
	if AudioExt[ext] == "" {
		return "", msg.New("“{name}” is not an audio file (MP3, M4A, AAC, OGG, OPUS, WAV, FLAC)", "name", name).Of(ErrInvalid)
	}
	if stem == "" {
		return "", msg.New("the file needs a name").Of(ErrInvalid)
	}
	root, err := l.openOwn(true)
	if err != nil {
		return "", err
	}
	defer root.Close()

	// First completely into a temporary file (hidden, so no scan sees it), then under its name.
	tmp, err := os.CreateTemp(l.own, ".upload-*")
	if err != nil {
		return "", err
	}
	tmpName := filepath.Base(tmp.Name())
	defer root.Remove(tmpName) // gone already if all went well
	size, err := io.Copy(tmp, r)
	if err == nil {
		err = tmp.Chmod(0o644) // CreateTemp makes it readable for the app only
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if size == 0 {
		return "", msg.New("the file “{name}” is empty", "name", name).Of(ErrInvalid)
	}

	l.files.Lock()
	defer l.files.Unlock()
	for n := 1; ; n++ {
		file := stem + ext
		if n > 1 {
			file = stem + " (" + strconv.Itoa(n) + ")" + ext
		}
		other, err := l.taken(file)
		if err != nil {
			return "", err
		}
		if other == "" {
			return ownPrefix + file, root.Rename(tmpName, file)
		}
		if same, err := sameContent(root, tmpName, other); err != nil {
			return "", err
		} else if same {
			return ownPrefix + other, nil
		}
	}
}

func sameContent(root *os.Root, a, b string) (bool, error) {
	fa, err := root.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := root.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	ia, err := fa.Stat()
	if err != nil {
		return false, err
	}
	if ib, err := fb.Stat(); err != nil || ia.Size() != ib.Size() {
		return false, err
	}
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, err := io.ReadFull(fa, bufA)
		nb, _ := io.ReadFull(fb, bufB)
		if !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// Rename gives a file of the app a new name (without extension, which stays) and returns the new path.
// It stays in its subfolder.
func (l *Library) Rename(file, name string) (string, error) {
	root, old, err := l.ownFile(file)
	if err != nil {
		return "", err
	}
	defer root.Close()
	ext := path.Ext(old)
	if strings.EqualFold(path.Ext(name), ext) {
		name = name[:len(name)-len(ext)]
	}
	stem := cleanStem(strings.NewReplacer("/", "_", `\`, "_").Replace(name))
	if stem == "" {
		return "", msg.New("the file needs a name").Of(ErrInvalid)
	}
	to := path.Join(path.Dir(old), stem+ext)
	l.files.Lock()
	defer l.files.Unlock()
	other, err := l.taken(to)
	if err != nil {
		return "", err
	}
	if other != "" && other != old {
		return "", ErrExists
	}
	if err := root.Rename(old, to); err != nil {
		return "", inUse(err)
	}
	return ownPrefix + to, nil
}

// Delete removes an uploaded file for good.
func (l *Library) Delete(file string) error {
	root, name, err := l.ownFile(file)
	if err != nil {
		return err
	}
	defer root.Close()
	l.files.Lock()
	defer l.files.Unlock()
	return inUse(root.Remove(name))
}

// validPath reports whether name is a path in the app's folder that a scan finds.
func validPath(name string) bool {
	return fs.ValidPath(name) && !strings.Contains(name, `\`) && !slices.ContainsFunc(strings.Split(name, "/"), SkipFolder)
}

// ownFile checks that file is an uploaded audio file and returns the folder and the name in it.
func (l *Library) ownFile(file string) (*os.Root, string, error) {
	name, ok := strings.CutPrefix(file, ownPrefix)
	if !ok {
		return nil, "", ErrNotOwn
	}
	if !validPath(name) || AudioExt[strings.ToLower(path.Ext(name))] == "" {
		return nil, "", ErrNotFound
	}
	root, err := l.openOwn(false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = ErrNotFound
		}
		return nil, "", err
	}
	if info, err := root.Stat(name); err != nil || !isFile(info.Mode()) {
		root.Close()
		return nil, "", ErrNotFound
	}
	return root, name, nil
}

// inUse explains why Windows does not rename or delete a file.
func inUse(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return ErrNotFound
	}
	return msg.New("the file cannot be changed, maybe it is being played: {error}", "error", err)
}
