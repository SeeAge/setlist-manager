package server

import (
	"errors"
	"net/http"

	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/transpose"
)

// registerTranspose: put a recording into the queue and see how far it is.
func registerTranspose(mux *http.ServeMux, queue *transpose.Queue) {
	mux.HandleFunc("GET /api/transpose", func(w http.ResponseWriter, r *http.Request) {
		jobs := []transpose.Job{}
		if queue != nil {
			jobs = queue.Jobs()
		}
		writeJSON(w, http.StatusOK, jobs)
	})
	if queue == nil {
		return
	}
	mux.HandleFunc("POST /api/recordings/{id}/{media}/transpose", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Semitones int  `json:"semitones"`
			Default   bool `json:"default"`
		}
		id, mediaID, ok := recordingIDs(w, r)
		if !ok || !readJSON(w, r, &in) {
			return
		}
		job, err := queue.Add(r.Context(), id, mediaID, in.Semitones, in.Default, identityOf(r).User)
		switch {
		case err == nil:
			writeJSON(w, http.StatusAccepted, job)
		case errors.Is(err, transpose.ErrInvalid):
			httpError(w, http.StatusBadRequest, err)
		case errors.Is(err, media.ErrNotFound):
			httpError(w, http.StatusNotFound, err)
		default:
			editorError(w, r, err)
		}
	}))
}
