package server

import (
	"net/http"
	"strconv"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// registerRecordings adds the audio page: view for everyone signed in, changes for repertoire (and admin).
// It only links files; for the files themselves see registerUploads.
func registerRecordings(mux *http.ServeMux, store *editor.Store, lib *media.Library) {
	mux.HandleFunc("GET /api/recordings", func(w http.ResponseWriter, r *http.Request) {
		list, err := store.ListRecordings(r.Context())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	// The files that no song uses.
	mux.HandleFunc("GET /api/recordings/unassigned", func(w http.ResponseWriter, r *http.Request) {
		var files []string
		if lib != nil {
			var err error
			if files, err = lib.Files(); err != nil {
				httpError(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		list, err := store.UnassignedFiles(r.Context(), files)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("POST /api/recordings", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var list []editor.NewRecording
		if !readJSON(w, r, &list) {
			return
		}
		known := map[string]bool{}
		if lib != nil {
			files, err := lib.Files()
			if err != nil {
				httpError(w, http.StatusServiceUnavailable, err)
				return
			}
			for _, f := range files {
				known[f] = true
			}
		}
		for _, x := range list {
			if !known[x.Path] {
				httpError(w, http.StatusBadRequest, msg.New("the file “{path}” is not in the MP3 folder", "path", media.DisplayPath(x.Path)))
				return
			}
		}
		ctx, setStep := recordStep(w, r)
		if err := store.AddRecordings(ctx, list, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		if lib != nil {
			lib.Scan(r.Context()) // links the new entries right away
		}
		writeJSON(w, http.StatusCreated, map[string]int{"added": len(list)})
	}))

	mux.HandleFunc("PUT /api/recordings/{id}/{media}", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var rec editor.Recording
		id, mediaID, ok := recordingIDs(w, r)
		if !ok || !readJSON(w, r, &rec) {
			return
		}
		rec.MediaID = mediaID
		ctx, setStep := recordStep(w, r)
		if err := store.UpdateRecording(ctx, id, rec, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		writeJSON(w, http.StatusOK, map[string]bool{"saved": true})
	}))

	mux.HandleFunc("DELETE /api/recordings/{id}/{media}", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		id, mediaID, ok := recordingIDs(w, r)
		if !ok {
			return
		}
		ctx, setStep := recordStep(w, r)
		if err := store.RemoveRecording(ctx, id, mediaID, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		w.WriteHeader(http.StatusNoContent)
	}))
}

func recordingIDs(w http.ResponseWriter, r *http.Request) (arrangement, mediaID int64, ok bool) {
	arrangement, ok = pathID(w, r)
	if !ok {
		return
	}
	mediaID, err := strconv.ParseInt(r.PathValue("media"), 10, 64)
	if err != nil || mediaID <= 0 {
		http.NotFound(w, r)
		return 0, 0, false
	}
	return arrangement, mediaID, true
}
