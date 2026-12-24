// Setlist-Manager web app: setlists and lyrics for the stage, also offline.
//
// Configuration via environment variables:
//
//	SV_ADDR           listen address (default ":8080"); without a password only this computer gets in
//	SV_LYRICS_DIR     folder with the lyrics DOCX files (default "data/lyrics")
//	SV_SETTINGS       JSON file with singer/guitar colors (optional)
//	SV_AUTH_USER      admin account (default "band"), created on the first start
//	SV_AUTH_PASSWORD  its password; without it there is no login: everybody on this computer is admin.
//	                  Changing user or password here later resets the account (see accounts.EnsureEnvUser)
//	SV_VIEWER_USER    optional read-only account for the first band (default "buehne")
//	SV_VIEWER_PASSWORD  its password; no such account when empty
//	SV_USERS_DB       SQLite database with users and sessions (default "users.sqlite" in the data folder)
//	SV_MEDIA_DIR      folder with the MP3s, e.g. the Nextcloud folder mounted read-only (default "data/media")
//	SV_BANDS_DIR      the bands, one folder each: <id>/setlist.sqlite (repertoire, gigs, setlists), optional
//	                  <id>/lyrics, <id>/media, <id>/setlists, <id>/audio (uploaded MP3s) (default "data/bands"; its parent is the data folder).
//	                  The folder of the first band is first-band in new installations; SV_LYRICS_DIR and SV_MEDIA_DIR belong to it.
//	SV_DB             former place of the first band's database (default "setlist.sqlite" in the data folder).
//	                  A database found there is moved into the band folder; if set, its folder is the data folder.
//	SV_DATA_DIR       former place of the first band's uploaded setlists, moved as well (default "setlists" in the data folder)
//	SV_MEDIA_DIR_<ID> MP3 folder of a further band, e.g. SV_MEDIA_DIR_SECOND_BAND (default <id>/media)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/server"
	"github.com/SeeAge/setlist-manager/ui"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check that the server answers on SV_ADDR and exit (for Docker)")
	demo := flag.Bool("demo", false, "fill an empty database with a small demo repertoire")
	flag.Parse()
	if *healthcheck {
		os.Exit(checkHealth())
	}
	if err := run(*demo); err != nil {
		slog.Error("startup failed", "err", err)
		os.Exit(1)
	}
}

func run(demo bool) error {
	if os.Getenv("SV_AUTH_PASSWORD") == "" {
		if os.Getenv("SV_REQUIRE_AUTH") == "1" {
			return errors.New("SV_AUTH_PASSWORD is empty: the server does not start without a password (SV_REQUIRE_AUTH=1)")
		}
		slog.Warn("no password set (SV_AUTH_PASSWORD): no login, only available on this computer")
	}
	settings, err := server.LoadSettings(os.Getenv("SV_SETTINGS"))
	if err != nil {
		return err
	}
	ctx := context.Background()
	dataDir, bandsDir, old := dataPlaces()
	firstID, err := firstBandID(dataDir)
	if err != nil {
		return err
	}
	dbFile, setlists, err := moveFirstBand(ctx, old, filepath.Join(bandsDir, firstID), dataDir)
	if err != nil {
		return err
	}
	first, err := openBand(ctx, bandFiles{
		id: firstID, name: nameFromID(firstID), db: dbFile,
		setlists: setlists,
		audio:    filepath.Join(bandsDir, firstID, "audio"),
		lyrics:   env("SV_LYRICS_DIR", "data/lyrics"),
		media:    env("SV_MEDIA_DIR", "data/media"),
	}, settings, demo)
	if err != nil {
		return err
	}
	bands := []server.Band{first}
	for _, f := range findBands(bandsDir, firstID) {
		// A damaged database of one band must not take the others down.
		b, err := openBand(ctx, f, settings, false)
		if err != nil {
			slog.Error("band skipped", "band", f.id, "err", err)
			continue
		}
		bands = append(bands, b)
	}
	users, err := accounts.Open(ctx, env("SV_USERS_DB", filepath.Join(dataDir, "users.sqlite")))
	if err != nil {
		return err
	}
	password := os.Getenv("SV_AUTH_PASSWORD")
	if password != "" {
		if err := envUsers(ctx, users, password, firstID); err != nil {
			return err
		}
	}
	handler, err := server.New(server.Config{
		Bands:        bands,
		BandFiles:    &bandFolders{ctx: ctx, dir: bandsDir, first: firstID, settings: settings},
		UI:           ui.Files,
		Accounts:     users,
		RequireLogin: password != "",
	})
	if err != nil {
		return err
	}
	addr := env("SV_ADDR", ":8080")
	if password == "" {
		handler = localHostOnly(handler)
	}
	listeners, err := listen(addr, password != "")
	if err != nil {
		return err
	}
	slog.Info("Setlist-Manager listening", "addr", addr, "bands", len(bands), "auth", password != "")
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return serve(srv, listeners)
}

// dataPlaces returns the data folder (users.sqlite), the folder of the bands and where the first band lay before.
func dataPlaces() (dataDir, bandsDir string, old oldPlace) {
	if file := os.Getenv("SV_DB"); file != "" {
		dataDir = filepath.Dir(file)
		bandsDir = env("SV_BANDS_DIR", filepath.Join(dataDir, "bands"))
	} else {
		bandsDir = env("SV_BANDS_DIR", filepath.Join("data", "bands"))
		dataDir = filepath.Dir(bandsDir)
	}
	return dataDir, bandsDir, oldPlace{
		db:       env("SV_DB", filepath.Join(dataDir, "setlist.sqlite")),
		setlists: env("SV_DATA_DIR", filepath.Join(dataDir, "setlists")),
	}
}

// envUsers takes over the accounts from the environment, so nobody is locked out by the change from
// the shared password to user accounts.
func envUsers(ctx context.Context, users *accounts.Store, password, firstBand string) error {
	admin := accounts.User{Login: env("SV_AUTH_USER", "band"), Admin: true}
	changed, err := users.EnsureEnvUser(ctx, "admin", admin, password)
	if err != nil {
		return fmt.Errorf("account from SV_AUTH_USER: %w", err)
	}
	if changed {
		slog.Info("admin account taken over from SV_AUTH_USER", "user", admin.Login)
	}
	viewer := accounts.User{Login: env("SV_VIEWER_USER", "buehne"), Band: firstBand}
	viewerPassword := os.Getenv("SV_VIEWER_PASSWORD")
	if viewerPassword == "" || strings.EqualFold(viewer.Login, admin.Login) {
		return nil
	}
	if changed, err = users.EnsureEnvUser(ctx, "viewer", viewer, viewerPassword); err != nil {
		return fmt.Errorf("account from SV_VIEWER_USER: %w", err)
	}
	if changed {
		slog.Info("read-only account taken over from SV_VIEWER_USER", "user", viewer.Login, "band", viewer.Band)
	}
	return nil
}

func checkHealth() int {
	addr := env("SV_ADDR", ":8080")
	if addr[0] == ':' {
		addr = "localhost" + addr
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + addr + "/health")
	if err != nil || res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
