// Setlist-Manager web app: setlists and lyrics for the stage, also offline.
//
// Configuration via environment variables:
//
//	SV_ADDR           listen address (default ":8080"); without a password only this computer gets in
//	SV_AUTH_USER      admin account (default "band"), created on the first start
//	SV_AUTH_PASSWORD  its password; without it there is no login: everybody on this computer is admin.
//	                  Changing user or password here later resets the account (see accounts.EnsureEnvUser)
//	SV_VIEWER_USER    optional read-only account for the first band (default "buehne")
//	SV_VIEWER_PASSWORD  its password; no such account when empty
//	SV_USERS_DB       SQLite database with users and sessions (default "users.sqlite" in the data folder)
//	SV_MUSIC_DIR      folder with the MP3s of all bands, only read, e.g. in a Nextcloud. Which of its subfolders
//	                  belongs to a band is chosen in the app under "Bands" (default: only MP3s uploaded in the app)
//	SV_NEXTCLOUD_URL  Nextcloud to sync the MP3s with, e.g. https://cloud.example.com (default: none). The folder
//	                  of each band is chosen in the app under "Bands"
//	SV_NEXTCLOUD_USER, SV_NEXTCLOUD_PASSWORD  its account, with an app password
//	SV_GOOGLE_CLIENT_ID, SV_GOOGLE_CLIENT_SECRET  OAuth client to write the gigs into a Google calendar (default: none).
//	                  Each band is connected in the app under "Bands"
//	SV_DISTANCES      "off" = do not look up the distances for the mileage log at OpenStreetMap; the users then enter
//	                  the kilometers by hand
//	SV_BANDS_DIR      the bands, one folder each: <id>/setlist.sqlite (repertoire, gigs, setlists), <id>/setlists,
//	                  <id>/audio (uploaded MP3s), optional <id>/lyrics (DOCX files for the import)
//	                  (default "data/bands"; its parent is the data folder)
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
	_ "time/tzdata" // the time zones of calendars, not in the Docker image

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/distance"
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
	ctx := context.Background()
	bandsDir := env("SV_BANDS_DIR", filepath.Join("data", "bands"))
	dataDir := filepath.Dir(bandsDir)
	if err := checkFormerSettings(bandsDir); err != nil {
		return err
	}
	users, err := accounts.Open(ctx, env("SV_USERS_DB", filepath.Join(dataDir, "users.sqlite")))
	if err != nil {
		return err
	}
	music := musicFolder{os.Getenv("SV_MUSIC_DIR")}
	var bands []server.Band
	firstID, err := openFirstBand(ctx, func(id string) error {
		f := filesOf(bandsDir, id)
		if f.former.value == "" {
			f.former = formerFirst(dataDir)
		}
		b, err := openBand(ctx, f, music, demo)
		bands = append(bands, b)
		return err
	}, users, dataDir, bandsDir)
	if err != nil {
		return err
	}
	for _, f := range findBands(bandsDir) {
		if f.id == firstID {
			continue
		}
		// A damaged database of one band must not take the others down.
		b, err := openBand(ctx, f, music, false)
		if err != nil {
			slog.Error("band skipped", "band", f.id, "err", err)
			continue
		}
		bands = append(bands, b)
	}
	ids := []string{firstID}
	for _, f := range findBands(bandsDir) {
		if f.id != firstID {
			ids = append(ids, f.id)
		}
	}
	if changed, err := users.AssignAdminBands(ctx, ids); err != nil {
		return err
	} else if changed {
		slog.Info("the administrators have been assigned all bands, this can be changed under Users", "bands", ids)
	}
	password := os.Getenv("SV_AUTH_PASSWORD")
	if password != "" {
		if err := envUsers(ctx, users, password, ids); err != nil {
			return err
		}
	}
	operator := server.Operator{Name: strings.TrimSpace(os.Getenv("SV_OPERATOR_NAME")), Contact: strings.TrimSpace(os.Getenv("SV_OPERATOR_CONTACT"))}
	if (operator.Name == "") != (operator.Contact == "") {
		slog.Warn("no privacy policy: it needs both SV_OPERATOR_NAME and SV_OPERATOR_CONTACT")
	}
	var distances *distance.Finder
	if os.Getenv("SV_DISTANCES") != "off" {
		if distances, err = distance.New(ctx, users.DB()); err != nil {
			return err
		}
	}
	handler, err := server.New(server.Config{
		Bands:        bands,
		BandFiles:    &bandFolders{ctx: ctx, dir: bandsDir, first: firstID, music: music},
		UI:           ui.Files,
		Accounts:     users,
		RequireLogin: password != "",
		Version:      appVersion(),
		AndroidApp:   filepath.Join(dataDir, "android", "setlist-manager.apk"),
		ExercisesDir: filepath.Join(dataDir, "exercises"),
		Distances:    distances,
		Operator:     operator,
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
	v := appVersion()
	slog.Info("Setlist-Manager listening", "version", v.Release, "commit", v.Commit, "addr", addr, "bands", len(bands), "auth", password != "")
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return serve(srv, listeners)
}

// checkFormerSettings looks for settings that are gone. The data folder must not change unnoticed: the app
// would start with an empty database.
func checkFormerSettings(bandsDir string) error {
	if file := os.Getenv("SV_DB"); file != "" {
		want, err1 := filepath.Abs(filepath.Join(filepath.Dir(file), "bands"))
		got, err2 := filepath.Abs(bandsDir)
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		if want != got {
			return fmt.Errorf("SV_DB is no longer used: remove it and set SV_BANDS_DIR=%s", want)
		}
	}
	if os.Getenv("SV_SETTINGS") != "" {
		slog.Warn("setting no longer used, please remove it (singer colors are in the app under People)", "setting", "SV_SETTINGS")
	}
	for _, key := range []string{"SV_DB", "SV_DATA_DIR", "SV_LYRICS_DIR"} {
		if os.Getenv(key) != "" {
			slog.Warn("setting no longer used, please remove it (lyrics to import: folder lyrics of the band)", "setting", key)
		}
	}
	return nil
}

// envUsers takes over the accounts from the environment, so nobody is locked out by the change from
// the shared password to user accounts. bands are all bands, the first band first.
func envUsers(ctx context.Context, users *accounts.Store, password string, bands []string) error {
	admin := accounts.User{Login: env("SV_AUTH_USER", "band"), Admin: true, Bands: bands}
	changed, err := users.EnsureEnvUser(ctx, "admin", admin, password)
	if err != nil {
		return fmt.Errorf("account from SV_AUTH_USER: %w", err)
	}
	if changed {
		slog.Info("admin account taken over from SV_AUTH_USER", "user", admin.Login)
	}
	viewer := accounts.User{Login: env("SV_VIEWER_USER", "buehne"), Bands: bands[:1]}
	viewerPassword := os.Getenv("SV_VIEWER_PASSWORD")
	if viewerPassword == "" || strings.EqualFold(viewer.Login, admin.Login) {
		return nil
	}
	if changed, err = users.EnsureEnvUser(ctx, "viewer", viewer, viewerPassword); err != nil {
		return fmt.Errorf("account from SV_VIEWER_USER: %w", err)
	}
	if changed {
		slog.Info("read-only account taken over from SV_VIEWER_USER", "user", viewer.Login, "band", bands[0])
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
