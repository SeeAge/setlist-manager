package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/server"
)

const (
	// deletedDir in the bands folder keeps the deleted bands as <id>_<time>. '_' is not allowed in an ID,
	// so neither can be mistaken for a band. Same folder tree, so moving never has to copy.
	deletedDir  = "_geloescht"
	deletedTime = "2006-01-02-150405"

	maxBandID = 40
)

// bandFolders implements server.BandFiles for the bands folder.
type bandFolders struct {
	ctx   context.Context // of the process; the MP3 scan of a band outlives the request that opened it
	dir   string
	first string // ID of the first band
	music musicFolder
}

func (b *bandFolders) Create(ctx context.Context, name string, inUse []string) (server.Band, error) {
	deleted, err := b.deletedFolders()
	if err != nil {
		return server.Band{}, err
	}
	taken := append([]string{b.first}, inUse...)
	for _, d := range deleted {
		taken = append(taken, d.ID)
	}
	base := idFromName(name)
	id := base
	for n := 2; ; n++ {
		there, err := exists(filepath.Join(b.dir, id)) // also folders that are not in use, e.g. with a damaged database
		if err != nil {
			return server.Band{}, err
		}
		if !there && !slices.Contains(taken, id) {
			break
		}
		id = base + "-" + strconv.Itoa(n)
	}
	files := filesOf(b.dir, id)
	root := filepath.Dir(files.db)
	band, err := func() (server.Band, error) {
		database, err := db.Open(ctx, files.db)
		if err != nil {
			return server.Band{}, err
		}
		if err := errors.Join(db.InitBand(ctx, database, name), database.Close()); err != nil {
			return server.Band{}, err
		}
		// Ready for the lyrics to be copied in.
		if err := os.MkdirAll(filepath.Join(root, "lyrics"), 0o755); err != nil {
			return server.Band{}, err
		}
		return b.Open(ctx, id)
	}()
	if err != nil {
		if err := os.RemoveAll(root); err != nil { // just created here
			slog.Warn("folder of a band that could not be created remains", "folder", root, "err", err)
		}
	}
	return band, err
}

func (b *bandFolders) Open(_ context.Context, id string) (server.Band, error) {
	return openBand(b.ctx, filesOf(b.dir, id), b.music, false)
}

func (b *bandFolders) Delete(ctx context.Context, id string) error {
	if id == b.first || !bandID.MatchString(id) {
		return server.ErrNoBand
	}
	files := filesOf(b.dir, id)
	if err := settle(ctx, files.db); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(b.dir, deletedDir), 0o755); err != nil {
		return err
	}
	return rename(filepath.Dir(files.db), filepath.Join(b.dir, deletedDir, id+"_"+time.Now().Format(deletedTime)))
}

// deletedFolders lists the deleted bands without their names, the latest first.
func (b *bandFolders) deletedFolders() ([]server.DeletedBand, error) {
	folders, err := os.ReadDir(filepath.Join(b.dir, deletedDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	list := []server.DeletedBand{}
	for _, f := range folders {
		id, at, _ := strings.Cut(f.Name(), "_")
		t, err := time.ParseInLocation(deletedTime, at, time.Local)
		if err != nil || !bandID.MatchString(id) {
			continue
		}
		if ok, err := exists(filepath.Join(b.dir, deletedDir, f.Name(), "setlist.sqlite")); err != nil || !ok {
			continue
		}
		list = append(list, server.DeletedBand{Folder: f.Name(), ID: id, Name: id, DeletedAt: t.Unix()})
	}
	slices.SortStableFunc(list, func(x, y server.DeletedBand) int { return int(y.DeletedAt - x.DeletedAt) })
	return list, nil
}

func (b *bandFolders) Deleted(ctx context.Context) ([]server.DeletedBand, error) {
	list, err := b.deletedFolders()
	for i, d := range list {
		name, err := nameInFile(ctx, filepath.Join(b.dir, deletedDir, d.Folder, "setlist.sqlite"))
		if err != nil {
			slog.Warn("name of a deleted band not readable", "folder", d.Folder, "err", err)
		} else if name != "" {
			list[i].Name = name
		}
	}
	return list, err
}

func nameInFile(ctx context.Context, file string) (string, error) {
	database, err := db.Connect(file)
	if err != nil {
		return "", err
	}
	defer database.Close()
	return db.BandName(ctx, database)
}

func (b *bandFolders) Restore(ctx context.Context, folder string) (server.Band, error) {
	list, err := b.deletedFolders()
	if err != nil {
		return server.Band{}, err
	}
	i := slices.IndexFunc(list, func(d server.DeletedBand) bool { return d.Folder == folder })
	if i < 0 {
		return server.Band{}, server.ErrNoBand
	}
	from, to := filepath.Join(b.dir, deletedDir, folder), filepath.Join(b.dir, list[i].ID)
	if there, err := exists(to); err != nil {
		return server.Band{}, err
	} else if there {
		return server.Band{}, msg.New("the folder {folder} already exists", "folder", to)
	}
	if err := rename(from, to); err != nil {
		return server.Band{}, err
	}
	band, err := b.Open(ctx, list[i].ID)
	if err != nil {
		return server.Band{}, errors.Join(err, rename(to, from))
	}
	return band, nil
}

var withoutAccents = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
	"á", "a", "à", "a", "â", "a", "å", "a", "ã", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ñ", "n", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ý", "y")

// idFromName makes the ID of a band from its name: "Die Ärzte & Co." → "die-aerzte-co".
func idFromName(name string) string {
	var id strings.Builder
	dash := false
	for _, r := range withoutAccents.Replace(strings.ToLower(name)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if dash && id.Len() > 0 {
				id.WriteByte('-')
			}
			dash = false
			id.WriteRune(r)
		case unicode.Is(unicode.Mn, r): // accent as a character of its own
		default:
			dash = true
		}
		if id.Len() >= maxBandID {
			break
		}
	}
	switch s := id.String(); {
	case s == "":
		return "band"
	case windowsDevice(s):
		return "band-" + s
	default:
		return s
	}
}

// windowsDevice reports names Windows does not allow for folders.
func windowsDevice(s string) bool {
	switch s {
	case "con", "prn", "aux", "nul":
		return true
	}
	return len(s) == 4 && (strings.HasPrefix(s, "com") || strings.HasPrefix(s, "lpt")) && s[3] >= '0' && s[3] <= '9'
}

func (b *bandFolders) Folder(folder string) (server.MusicFolder, error) {
	return b.music.Folder(folder)
}

func (b *bandFolders) Choose(ctx context.Context, band server.Band, folder string) error {
	return b.music.Choose(ctx, band, folder)
}

func (b *bandFolders) Music() string { return b.music.dir }
