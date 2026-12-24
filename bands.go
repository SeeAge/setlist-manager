package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/lyrics"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/server"
	"github.com/SeeAge/setlist-manager/internal/setlist"
	"github.com/SeeAge/setlist-manager/internal/sheets"
	"github.com/SeeAge/setlist-manager/internal/transpose"
)

// defaultBandID is the folder and ID of the first band in a new installation, see firstBandID.
// The first band keeps the API without prefix, so setlists saved on devices before there were
// several bands stay valid.
const defaultBandID = "first-band"

// bandFiles is where the data of one band lies.
type bandFiles struct {
	id, name                    string // name: used until the database has one (app_setting 'band.name')
	db, setlists, lyrics, media string
	audio                       string // files uploaded in the app
}

var bandID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// firstBandID returns the ID of the first band. An installation that already has data tells it by the
// name of its note (see movedSuffix), so the band keeps its folder and its users.
func firstBandID(dataDir string) (string, error) {
	notes, err := filepath.Glob(filepath.Join(dataDir, "*"+movedSuffix))
	if err != nil {
		return "", err
	}
	var ids []string
	for _, n := range notes {
		if id := strings.TrimSuffix(filepath.Base(n), movedSuffix); bandID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	switch len(ids) {
	case 0:
		return defaultBandID, nil
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("several files *%s in %s, keep only the one of the first band: %s", movedSuffix, dataDir, strings.Join(ids, ", "))
}

// nameFromID is shown until the first band gets a name in the app: "first-band" → "First Band".
func nameFromID(id string) string {
	words := strings.Split(id, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// findBands returns the further bands in dir: every folder with a setlist.sqlite except the band first, by ID.
func findBands(dir, first string) []bandFiles {
	folders, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("bands folder not readable", "dir", dir, "err", err)
		}
		return nil
	}
	var bands []bandFiles
	for _, f := range folders {
		id := f.Name()
		root := filepath.Join(dir, id)
		file := filepath.Join(root, "setlist.sqlite")
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if id == first {
			continue // opened on its own, see moveFirstBand
		}
		if !bandID.MatchString(id) {
			slog.Warn("band skipped: folder name must be an ID of a-z, 0-9 and '-'", "folder", root)
			continue
		}
		bands = append(bands, filesOf(dir, id))
	}
	return bands
}

// filesOf returns where the data of the further band id lies in the bands folder dir.
func filesOf(dir, id string) bandFiles {
	root := filepath.Join(dir, id)
	return bandFiles{
		id: id, name: id, db: filepath.Join(root, "setlist.sqlite"),
		setlists: filepath.Join(root, "setlists"),
		audio:    filepath.Join(root, "audio"),
		lyrics:   filepath.Join(root, "lyrics"),
		media:    env("SV_MEDIA_DIR_"+strings.ToUpper(strings.ReplaceAll(id, "-", "_")), filepath.Join(root, "media")),
	}
}

// openBand opens the database of a band and starts linking its MP3s. Both end
// with Band.Close.
func openBand(ctx context.Context, f bandFiles, settings server.StageSettings, demo bool) (server.Band, error) {
	log := slog.With("band", f.id)
	store, err := setlist.NewStore(f.setlists)
	if err != nil {
		return server.Band{}, err
	}
	database, err := db.Open(ctx, f.db)
	if err != nil {
		return server.Band{}, err
	}
	if demo {
		if loaded, err := db.LoadDemo(ctx, database); err != nil {
			database.Close()
			return server.Band{}, err
		} else if loaded {
			log.Info("demo repertoire loaded")
		}
	}
	name, err := db.BandName(ctx, database)
	if err != nil {
		database.Close()
		return server.Band{}, err
	}
	if name == "" {
		name = f.name
	}
	texts := lyrics.NewStore(database)
	// First start: take over the DOCX lyrics once, so the stage keeps working right away.
	// Later imports run from the lyrics page; existing texts are never overwritten.
	if list, err := texts.List(ctx); err == nil && len(list) == 0 {
		if _, err := os.Stat(f.lyrics); err != nil {
			log.Warn("lyrics folder not found", "dir", f.lyrics)
		} else if report, err := texts.ImportDocx(ctx, f.lyrics); err != nil {
			log.Warn("lyrics import failed", "err", err)
		} else if report.Imported > 0 {
			log.Info("lyrics imported from DOCX", "imported", report.Imported, "linked", report.Linked, "failed", len(report.Failed))
		}
	}
	// Once: colors of texts imported before the color conventions become voices (Duett, Publikum, …).
	if n, err := texts.MapImportedColors(ctx); err != nil {
		log.Warn("mapping lyrics colors failed", "err", err)
	} else if n > 0 {
		log.Info("lyrics colors mapped to voices", "texts", n)
	}
	notes := sheets.NewStore(database)
	if err := notes.PruneImages(ctx); err != nil {
		log.Warn("removing unused sheet images failed", "err", err)
	}
	// The MP3 folder is only linked, uploads go to the audio folder of the band (scan at start, every 10 minutes, on demand).
	library := media.New(database, f.media, f.audio)
	lastMediaErr := ""
	ctx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		library.Run(ctx, 10*time.Minute, func(rep media.Report, err error) {
			switch {
			case ctx.Err() != nil: // band closed
			case err != nil && err.Error() == lastMediaErr: // already reported
			case err != nil:
				lastMediaErr = err.Error()
				log.Warn("MP3 folder not readable", "dir", f.media, "err", err)
			case rep.NewlyFound > 0 || rep.Lost > 0 || lastMediaErr != "":
				lastMediaErr = ""
				log.Info("MP3s linked", "files", rep.Files, "linked", rep.Linked, "new", rep.NewlyFound, "lost", rep.Lost, "missing", len(rep.Missing))
			}
		})
	}()
	songs := editor.NewStore(database)
	var transposer *transpose.Queue
	if tools, ok := transpose.FindTools(); ok {
		transposer = transpose.NewQueue(tools, library, songs)
	}
	log.Info("band opened", "name", name, "db", f.db, "lyrics", f.lyrics, "media", f.media, "transpose", transposer != nil)
	return server.Band{
		ID: f.id, Name: name,
		Store:     store,
		Editor:    songs,
		Texts:     texts,
		Sheets:    notes,
		Lyrics:    server.NewLyrics(f.lyrics, texts),
		Settings:  settings,
		Transpose: transposer,
		Media:     library,
		Close: func() error {
			stop()
			if transposer != nil {
				transposer.Close()
			}
			select {
			case <-stopped:
			case <-time.After(5 * time.Second): // slow network folder
			}
			return database.Close()
		},
	}, nil
}
