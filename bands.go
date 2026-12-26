package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/cloud"
	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/gcal"
	"github.com/SeeAge/setlist-manager/internal/lyrics"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/server"
	"github.com/SeeAge/setlist-manager/internal/setlist"
	"github.com/SeeAge/setlist-manager/internal/sheets"
	"github.com/SeeAge/setlist-manager/internal/transpose"
)

// bandFiles is where the data of one band lies.
type bandFiles struct {
	id, name                    string // name: used until the database has one (app_setting 'band.name')
	db, setlists, lyrics, media string
	audio                       string // files uploaded in the app
	former                      formerSetting
}

var bandID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// nameFromID is shown until the band gets a name in the app: "first-band" → "First Band".
func nameFromID(id string) string {
	words := strings.Split(id, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// findBands returns the bands in dir: every folder with a setlist.sqlite, by ID.
func findBands(dir string) []bandFiles {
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
		if !isFile(filepath.Join(dir, id, "setlist.sqlite")) {
			continue
		}
		if !bandID.MatchString(id) {
			slog.Warn("band skipped: folder name must be an ID of a-z, 0-9 and '-'", "folder", filepath.Join(dir, id))
			continue
		}
		bands = append(bands, filesOf(dir, id))
	}
	return bands
}

// filesOf returns where the data of the band id lies in the bands folder dir.
func filesOf(dir, id string) bandFiles {
	root := filepath.Join(dir, id)
	old := "SV_MEDIA_DIR_" + strings.ToUpper(strings.ReplaceAll(id, "-", "_"))
	return bandFiles{
		id: id, name: nameFromID(id), db: filepath.Join(root, "setlist.sqlite"),
		setlists: filepath.Join(root, "setlists"),
		audio:    filepath.Join(root, "audio"),
		lyrics:   filepath.Join(root, "lyrics"),
		media:    filepath.Join(root, "media"),
		former:   formerSetting{old, os.Getenv(old)},
	}
}

// formerSetting is the variable that gave the MP3 folder of a band before it was chosen in the app.
type formerSetting struct{ name, value string }

// formerFirst returns the setting of the first band, which had variables of its own.
func formerFirst(dataDir string) formerSetting {
	if v := os.Getenv("SV_MEDIA_DIR"); v != "" {
		return formerSetting{"SV_MEDIA_DIR", v}
	}
	if os.Getenv("SV_HOST_MEDIA") != "" {
		return formerSetting{"SV_HOST_MEDIA", formerMediaMount}
	}
	if dir := filepath.Join(dataDir, "media"); filled(dir) { // the default
		return formerSetting{"folder data/media", dir}
	}
	return formerSetting{}
}

// cloudClient returns the connection to the Nextcloud account the MP3s are synced with, nil if none is set.
func cloudClient(log *slog.Logger) *cloud.Client {
	address := os.Getenv("SV_NEXTCLOUD_URL")
	if address == "" {
		return nil
	}
	client, err := cloud.NewClient(address, os.Getenv("SV_NEXTCLOUD_USER"), os.Getenv("SV_NEXTCLOUD_PASSWORD"))
	if err != nil {
		log.Warn("no sync with the Nextcloud (SV_NEXTCLOUD_URL, SV_NEXTCLOUD_USER, SV_NEXTCLOUD_PASSWORD)", "err", err)
		return nil
	}
	return client
}

// openBand opens the database of a band and starts linking its MP3s. Both end
// with Band.Close.
func openBand(ctx context.Context, f bandFiles, music musicFolder, demo bool) (server.Band, error) {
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
			log.Info("no lyrics to import", "dir", f.lyrics)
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
	mp3s, err := music.rootOf(ctx, database, f, log)
	if err != nil {
		database.Close()
		return server.Band{}, err
	}
	library := media.New(database, mp3s, f.audio)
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
				log.Warn("MP3 folder not readable", "dir", library.Root(), "err", err)
			case rep.NewlyFound > 0 || rep.Lost > 0 || lastMediaErr != "":
				lastMediaErr = ""
				log.Info("MP3s linked", "files", rep.Files, "linked", rep.Linked, "new", rep.NewlyFound, "lost", rep.Lost, "missing", len(rep.Missing))
			}
		})
	}()
	songs := editor.NewStore(database)
	server.TagUploads(library, songs)
	var transposer *transpose.Queue
	if tools, ok := transpose.FindTools(); ok {
		transposer = transpose.NewQueue(tools, library, songs)
	}
	var sync *cloud.Sync
	if client := cloudClient(log); client != nil {
		sync = cloud.NewSync(client, library, songs)
	}
	var calendar *gcal.Sync
	if id, secret := os.Getenv("SV_GOOGLE_CLIENT_ID"), os.Getenv("SV_GOOGLE_CLIENT_SECRET"); id != "" && secret != "" {
		calendar = gcal.NewSync(gcal.NewClient(id, secret), songs)
	}
	log.Info("band opened", "name", name, "db", f.db, "lyrics", f.lyrics, "media", mp3s, "transpose", transposer != nil, "nextcloud", sync != nil, "calendar", calendar != nil)
	return server.Band{
		ID: f.id, Name: name,
		Store:     store,
		Editor:    songs,
		Texts:     texts,
		Sheets:    notes,
		Lyrics:    server.NewLyrics(f.lyrics, texts),
		Transpose: transposer,
		Media:     library,
		Cloud:     sync,
		Calendar:  calendar,
		Close: func() error {
			stop()
			if transposer != nil {
				transposer.Close()
			}
			library.Close()
			if sync != nil {
				sync.Close()
			}
			if calendar != nil {
				calendar.Close()
			}
			select {
			case <-stopped:
			case <-time.After(5 * time.Second): // slow network folder
			}
			return database.Close()
		},
	}, nil
}
