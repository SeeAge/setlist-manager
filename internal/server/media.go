package server

import (
	"context"
	"errors"
	"mime"
	"net/http"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/id3"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

const maxAudioFile = 200 << 20 // bytes, enough for a long WAV

// registerMedia serves the MP3s and the link status, and changes the files uploaded in the app.
func registerMedia(mux *http.ServeMux, cfg Band) {
	lib := cfg.Media
	mux.HandleFunc("GET /api/media", func(w http.ResponseWriter, r *http.Request) {
		if lib == nil {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		if identityOf(r).person != 0 { // the state of the MP3 folder is no business of substitutes
			writeJSON(w, http.StatusOK, map[string]any{"enabled": true})
			return
		}
		canSync := false
		if cfg.Cloud != nil && identityOf(r).Can(RoleRepertoire) {
			st, err := cfg.Cloud.Status(r.Context())
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			canSync = st.Folder != ""
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "report": lib.LastReport(),
			"canScan": identityOf(r).Can(RoleRepertoire), "canSync": canSync, "canTranspose": cfg.Transpose != nil && identityOf(r).Can(RoleRepertoire),
			"canUpload": cfg.Editor != nil && lib.CanUpload() && identityOf(r).Can(RoleRepertoire)})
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

	// The sync with the Nextcloud: start it and see how far it is. Its folder is chosen by admins (bandadmin.go).
	if cfg.Cloud != nil {
		syncStatus := func(w http.ResponseWriter, r *http.Request, code int) {
			st, err := cfg.Cloud.Status(r.Context())
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, code, st)
		}
		mux.HandleFunc("GET /api/media/sync", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
			syncStatus(w, r, http.StatusOK)
		}))
		mux.HandleFunc("POST /api/media/sync", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
			cfg.Cloud.Start()
			syncStatus(w, r, http.StatusAccepted)
		}))
	}

	// File names below the media root, to pick one in the song form.
	mux.HandleFunc("GET /api/media/files", func(w http.ResponseWriter, r *http.Request) {
		files, err := lib.Files()
		if err != nil {
			httpError(w, http.StatusServiceUnavailable, err)
			return
		}
		writeJSON(w, http.StatusOK, files)
	})

	if cfg.Editor != nil {
		registerUploads(mux, lib, cfg.Editor)
		registerTags(mux, lib, cfg.Editor)
	}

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

// registerUploads: upload, rename and delete files in the app's own folder. The MP3 folder is never changed.
func registerUploads(mux *http.ServeMux, lib *media.Library, store *editor.Store) {
	// The body is the file itself, so it goes straight to the disk however large it is.
	mux.HandleFunc("POST /api/media/files", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		file, err := lib.Upload(r.URL.Query().Get("name"), http.MaxBytesReader(w, r.Body, maxAudioFile))
		if err != nil {
			mediaError(w, err)
			return
		}
		lib.Scan(r.Context()) // songs that only have the name of the file get it right away
		writeJSON(w, http.StatusCreated, map[string]string{"path": file})
	}))

	mux.HandleFunc("PUT /api/media/files", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Path string `json:"path"`
			Name string `json:"name"`
			// For MP3s; without them the tags follow the name.
			Tags *id3.Tags `json:"tags"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		var before fileTags
		if in.Tags == nil {
			if t, err := lib.TagsOf(in.Path); err == nil {
				if n, err := tagNamer(r.Context(), lib, store); err == nil {
					before = fileTags{t, suggested(n, in.Path, in.Path)}
				}
			}
		}
		file, err := lib.Rename(in.Path, in.Name)
		if err != nil {
			mediaError(w, err)
			return
		}
		// From here on the request must not be cut off half way.
		ctx := context.WithoutCancel(r.Context())
		if file != in.Path {
			if err := store.FileRenamed(ctx, in.Path, file, identityOf(r).User); err != nil {
				if _, back := lib.Rename(file, media.DisplayPath(in.Path)); back != nil {
					err = errors.Join(err, back)
				}
				httpError(w, http.StatusInternalServerError, err)
				return
			}
		}
		// The file has its new name already, so a problem with the tags is only reported.
		out := map[string]any{"path": file}
		var tagErr error
		if in.Tags != nil {
			tagErr = setTags(lib, file, "", *in.Tags)
		} else if file != in.Path && before.Path != "" {
			tagErr = renamedTags(ctx, lib, store, before, file)
		}
		if tagErr != nil {
			out["tagError"] = asMessage(tagErr)
		}
		lib.Scan(ctx)
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("DELETE /api/media/files", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Query().Get("path")
		if err := lib.Delete(file); err != nil {
			mediaError(w, err)
			return
		}
		if err := store.FileDeleted(context.WithoutCancel(r.Context()), file, identityOf(r).User); err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

func mediaError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		httpError(w, http.StatusRequestEntityTooLarge, msg.New("the file is too large (max. {max} MB)", "max", maxAudioFile>>20))
	case errors.Is(err, media.ErrNotFound):
		httpError(w, http.StatusNotFound, err)
	case errors.Is(err, media.ErrExists):
		httpError(w, http.StatusConflict, err)
	case errors.Is(err, media.ErrInvalid), errors.Is(err, media.ErrNotOwn), errors.Is(err, media.ErrNoTags):
		httpError(w, http.StatusBadRequest, err)
	default:
		httpError(w, http.StatusInternalServerError, err)
	}
}
