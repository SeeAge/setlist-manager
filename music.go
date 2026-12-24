package main

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/server"
)

// musicFolder is the common music folder of all bands (SV_MUSIC_DIR), only read. An admin chooses the
// subfolder of each band in the app; it is kept in the database of the band.
type musicFolder struct {
	dir string // "" = none
}

// at returns the place of a chosen folder.
func (m musicFolder) at(folder string) string {
	return filepath.Join(m.dir, filepath.FromSlash(folder))
}

// Folder looks into a folder of the music folder ("." = the music folder itself).
func (m musicFolder) Folder(folder string) (server.MusicFolder, error) {
	found := server.MusicFolder{Folder: folder, Folders: []string{}}
	if m.dir == "" {
		return found, msg.New("no music folder set (SV_MUSIC_DIR)")
	}
	if !fs.ValidPath(folder) {
		return found, server.ErrNoFolder
	}
	root, err := os.OpenRoot(m.dir) // no way out through links
	if err != nil {
		return found, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), folder)
	if errors.Is(err, fs.ErrNotExist) {
		return found, server.ErrNoFolder
	}
	if err != nil {
		return found, err
	}
	for _, e := range entries {
		switch {
		case e.IsDir() && !media.SkipFolder(e.Name()):
			found.Folders = append(found.Folders, e.Name())
		case media.IsAudio(e):
			found.Files++
		}
	}
	return found, nil
}

// Choose makes folder the MP3 folder of the band, "" = none.
func (m musicFolder) Choose(ctx context.Context, b server.Band, folder string) error {
	root := ""
	if folder != "" {
		if _, err := m.Folder(folder); err != nil {
			return err
		}
		root = m.at(folder)
	}
	if err := db.SetMediaFolder(ctx, b.Editor.DB(), folder); err != nil {
		return err
	}
	b.Media.SetRoot(root)
	return nil
}

// rootOf returns the MP3 folder of a band, "" = none.
func (m musicFolder) rootOf(ctx context.Context, d *sql.DB, f bandFiles, log *slog.Logger) (string, error) {
	folder, chosen, err := db.MediaFolder(ctx, d)
	if err != nil {
		return "", err
	}
	if chosen {
		if f.former.value != "" {
			log.Info("setting no longer needed, the MP3 folder is chosen in the app", "setting", f.former.name)
		}
		if folder == "" {
			return "", nil
		}
		if m.dir == "" {
			log.Warn("no music folder set (SV_MUSIC_DIR), the MP3s of the band are not available", "folder", folder)
			return "", nil
		}
		return m.at(folder), nil
	}
	if f.former.value == "" {
		if filled(f.media) { // MP3s copied into the folder of the band
			return f.media, nil
		}
		return "", nil
	}
	// Up to now the folder was set for each band with a variable: take it over, once.
	folder, inside := m.formerFolder(f.former.value)
	if inside && isDir(m.at(folder)) {
		if err := db.SetMediaFolder(ctx, d, folder); err != nil {
			return "", err
		}
		log.Info("MP3 folder taken over, the setting is no longer needed", "setting", f.former.name, "folder", folder)
		return m.at(folder), nil
	}
	log.Warn("MP3 folder is not in the music folder (SV_MUSIC_DIR, with Docker SV_HOST_MUSIC); choose one in the app under Bands",
		"setting", f.former.name, "folder", f.former.value)
	return f.former.value, nil
}

// Places in the container where docker-compose.yml used to mount the MP3s of the first band (SV_HOST_MEDIA)
// and the common music folder (SV_HOST_MUSIC).
const formerMediaMount, formerMusicMount = "/data/media", "/data/musik"

// formerFolder translates the path from a former setting into a folder of the music folder.
func (m musicFolder) formerFolder(old string) (folder string, ok bool) {
	if m.dir == "" {
		return "", false
	}
	// docker-compose.yml passes .env on, so the paths on the host are known here.
	if hostMusic := os.Getenv("SV_HOST_MUSIC"); hostMusic != "" {
		if hostMedia := os.Getenv("SV_HOST_MEDIA"); hostMedia != "" {
			if rest, ok := below(formerMediaMount, old); ok {
				old = path.Join(hostMedia, rest)
			}
		}
		if folder, ok := below(formerMusicMount, old); ok {
			return folder, true
		}
		if folder, ok := below(hostMusic, old); ok {
			return folder, true
		}
	}
	dir, err := filepath.Abs(m.dir)
	if err != nil {
		return "", false
	}
	if old, err = filepath.Abs(old); err != nil {
		return "", false
	}
	rel, err := filepath.Rel(dir, old)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// below returns p relative to dir, both with slashes; false if it is not below it.
func below(dir, p string) (string, bool) {
	dir, p = path.Clean(dir), path.Clean(p)
	if p == dir {
		return ".", true
	}
	return strings.CutPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// filled reports whether dir is a folder with something in it.
func filled(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}
