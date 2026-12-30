// Package server provides the HTTP API and serves the web app.
package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/cloud"
	"github.com/SeeAge/setlist-manager/internal/distance"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/gcal"
	"github.com/SeeAge/setlist-manager/internal/lyrics"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/setlist"
	"github.com/SeeAge/setlist-manager/internal/sheets"
	"github.com/SeeAge/setlist-manager/internal/transpose"
)

const maxUpload = 2 << 20

// Band is one band with its own data: repertoire, persons, lyrics, gigs, setlists and MP3s.
type Band struct {
	// ID is the fixed short name in URLs and folders ("acoustic-duo"), Name the one people see.
	ID, Name string
	Store    *setlist.Store
	Lyrics   *Lyrics
	// Editor stores gigs and setlists in SQLite; nil disables the editor.
	Editor *editor.Store
	// Texts stores the lyrics in SQLite; nil disables the lyrics editor.
	Texts *lyrics.Store
	// Sheets stores the sheets of the keyboarder in SQLite; nil disables them.
	Sheets *sheets.Store
	// Media links and serves the MP3s from the Nextcloud folder; nil = no MP3s.
	Media *media.Library

	// Transpose makes recordings higher or lower; nil = the programs for it are not installed.
	Transpose *transpose.Queue

	// Cloud syncs the MP3s with a Nextcloud; nil = no account set.
	Cloud *cloud.Sync

	// Calendar writes the gigs into a Google calendar; nil = no access to Google set.
	Calendar *gcal.Sync

	// Close ends the background work of the band and closes its database; nil = nothing to close.
	Close func() error

	base     string          // URL prefix of the band's API, set by the registry
	accounts *accounts.Store // users of all bands, set by the registry; nil = no user administration
}

func (b Band) close() error {
	if b.Close == nil {
		return nil
	}
	return b.Close()
}

// Config wires the server together.
type Config struct {
	// Bands: the first one is reachable under /api/…, every other one under /bands/<id>/api/….
	Bands []Band
	// BandFiles lets admins create, rename and delete bands; nil = the bands are fixed.
	BandFiles BandFiles
	// UI is the embedded web app (index.html, js, css, sw.js, …).
	UI fs.FS
	// Accounts stores users and sessions; nil = no user administration.
	Accounts *accounts.Store
	// RequireLogin: without a session only the app files are served. When off (local use), everybody is admin.
	RequireLogin bool
	// Version is shown on the overview.
	Version Version
	// AndroidApp is the path of the installation file of the Android app, which need not exist; "" = not offered.
	AndroidApp string
	// ExercisesDir is the folder for the exercises of the users, created when needed; "" = not offered.
	ExercisesDir string
	// Distances looks up the kilometers for the mileage log; nil = users enter them by hand.
	Distances *distance.Finder
	// Operator is named on the public pages /about and /privacy; without a name and a contact there are none.
	Operator Operator
}

// Version is what is running: a release or, without one, a dev version.
type Version struct {
	Release string `json:"release,omitempty"` // tag, e.g. v1.2.0
	Commit  string `json:"commit,omitempty"`  // full hash
}

// New returns the HTTP handler.
func New(cfg Config) (http.Handler, error) {
	version, err := uiVersion(cfg.UI)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	if cfg.RequireLogin && cfg.Accounts == nil {
		return nil, errors.New("login is not possible without a user database")
	}
	bands, err := newRegistry(cfg.Bands, cfg.Accounts)
	if err != nil {
		return nil, err
	}
	own := newExercises(cfg)
	registerBands(mux, bands, own)
	if own != nil {
		registerExercises(mux, own)
	}
	if cfg.BandFiles != nil {
		registerBandAdmin(mux, bands, cfg)
	}
	if cfg.Accounts != nil {
		registerAccounts(mux, cfg, bands, own)
		registerLogbook(mux, cfg.Accounts, bands, cfg.Distances)
	}
	registerPlayer(mux, cfg, bands, own)
	if cfg.AndroidApp != "" {
		registerAndroidApp(mux, cfg.AndroidApp)
	}

	if cfg.Operator.Name != "" && cfg.Operator.Contact != "" {
		registerPublicPages(mux, cfg.Operator, cfg.Bands[0].Calendar != nil, cfg.Bands[0].Cloud != nil, cfg.Distances != nil)
	}

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })

	// The service worker gets the app version, so a new deployment updates the offline cache.
	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(cfg.UI, "sw.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write([]byte(strings.ReplaceAll(string(data), "__APP_VERSION__", version)))
	})

	files := http.FileServerFS(cfg.UI)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})

	var h http.Handler = mux
	h = sameOrigin(h)
	h = securityHeaders(h)
	h = authenticate(h, cfg)
	return h, nil
}

// bandAPI is the API of one band (/api/…).
func bandAPI(cfg Band) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		s, err := stageSettings(r.Context(), cfg)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, s)
	})

	mux.HandleFunc("GET /api/setlists", func(w http.ResponseWriter, r *http.Request) {
		list, err := cfg.Store.List()
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		if cfg.Editor != nil {
			edited, err := stageSummaries(r.Context(), cfg)
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			list = append(edited, list...)
		}
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("GET /api/setlists/{id}", func(w http.ResponseWriter, r *http.Request) {
		var sl setlist.Setlist
		var err error
		if n, ok := parseStageID(r.PathValue("id")); ok && cfg.Editor != nil {
			sl, err = stageSetlist(r.Context(), cfg.Editor, n, cfg.base)
			if errors.Is(err, editor.ErrNotFound) {
				err = setlist.ErrNotFound
			}
		} else {
			sl, err = cfg.Store.Get(r.PathValue("id"))
		}
		if errors.Is(err, setlist.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		sl.MissingLyrics = cfg.Lyrics.Missing(r.Context(), sl)
		writeJSON(w, http.StatusOK, sl)
	})

	mux.HandleFunc("POST /api/setlists", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxUpload+64<<10)
		file, header, err := r.FormFile("file")
		if err != nil {
			httpError(w, http.StatusBadRequest, msg.New("no file uploaded (max. {max} MB)", "max", 2))
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, maxUpload))
		if err != nil {
			httpError(w, http.StatusBadRequest, err)
			return
		}
		entries, err := setlist.ParseCSV(data)
		if err != nil {
			httpError(w, http.StatusBadRequest, err)
			return
		}
		if len(entries) == 0 {
			httpError(w, http.StatusBadRequest, msg.New("the CSV contains no songs"))
			return
		}
		name := strings.TrimSuffix(path.Base(strings.ReplaceAll(header.Filename, `\`, "/")), path.Ext(header.Filename))
		if strings.TrimSpace(name) == "" || name == "." {
			name = "Setliste"
		}
		sl, err := cfg.Store.Add(name, entries)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		sl.MissingLyrics = cfg.Lyrics.Missing(r.Context(), sl)
		writeJSON(w, http.StatusCreated, sl)
	}))

	mux.HandleFunc("DELETE /api/setlists/{id}", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		if _, ok := parseStageID(r.PathValue("id")); ok {
			httpError(w, http.StatusBadRequest, msg.New("setlists from the editor are deleted in the editor"))
			return
		}
		err := cfg.Store.Delete(r.PathValue("id"))
		if errors.Is(err, setlist.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	registerEditor(mux, cfg)
	registerTexts(mux, cfg)
	registerSheets(mux, cfg)
	registerMedia(mux, cfg)
	registerCalendar(mux, cfg)

	mux.HandleFunc("GET /api/lyrics/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		html, ok := cfg.Lyrics.HTML(r.Context(), name)
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"fileName": name, "html": html})
	})
	return kickCalendar(mux, cfg.Calendar)
}

// uiVersion is a hash over all embedded UI files.
func uiVersion(ui fs.FS) (string, error) {
	h := sha256.New()
	err := fs.WalkDir(ui, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(ui, p)
		if err != nil {
			return err
		}
		io.WriteString(h, p)
		h.Write(data)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12], err
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; media-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response", "err", err)
	}
}

// httpError answers with the English text and, for the messages of the app, with what it needs to translate them.
func httpError(w http.ResponseWriter, status int, err error) {
	if status >= 500 {
		slog.Error("request failed", "err", err)
	}
	writeJSON(w, status, struct {
		Error   string       `json:"error"`
		Details *msg.Message `json:"details,omitempty"`
	}{err.Error(), msg.From(err)})
}
