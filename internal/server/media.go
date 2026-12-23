package server

import (
	"errors"
	"mime"
	"net/http"

	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// registerMedia serves the MP3s from the Nextcloud folder (read-only) and the link status.
func registerMedia(mux *http.ServeMux, cfg Band) {
	lib := cfg.Media
	mux.HandleFunc("GET /api/media", func(w http.ResponseWriter, r *http.Request) {
		if lib == nil {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "report": lib.LastReport(),
			"canScan": identityOf(r).Can(RoleRepertoire)})
	})
	if lib == nil {
		return
	}

	mux.HandleFunc("POST /api/media/scan", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		rep, err := lib.Scan(r.Context())
		if err != nil && !rep.RootOK {
			httpError(w, http.StatusServiceUnavailable, msg.New("MP3 folder not readable: {error}", "error", err))
			return
		}
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	}))

	// File names below the media root, to pick one in the song form.
	mux.HandleFunc("GET /api/media/files", func(w http.ResponseWriter, r *http.Request) {
		files, err := lib.Files()
		if err != nil {
			httpError(w, http.StatusServiceUnavailable, err)
			return
		}
		writeJSON(w, http.StatusOK, files)
	})

	mux.HandleFunc("GET /api/media/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		a, err := lib.Open(r.Context(), id)
		if errors.Is(err, media.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		defer a.Close()
		w.Header().Set("Content-Type", a.Mime)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": a.Name}))
		// The URL carries the file version (?v=), so a matching request may be cached for good.
		if r.URL.Query().Get("v") == a.Version {
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "private, no-cache")
		}
		http.ServeContent(w, r, a.Name, a.ModTime, a.File) // Range requests: seeking in the player
	})
}
