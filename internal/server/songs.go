package server

import (
	"context"
	"net/http"
	"strconv"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
)

// registerSongs adds the Songbase API: view for everyone signed in, changes for repertoire (and admin).
func registerSongs(mux *http.ServeMux, store *editor.Store, lib *media.Library) {
	mux.HandleFunc("GET /api/songs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		d, err := store.GetSong(r.Context(), id)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	})

	save := func(create bool) http.HandlerFunc {
		return requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
			var d editor.SongDetail
			if !readJSON(w, r, &d) {
				return
			}
			if create {
				d.ID = 0
			} else {
				id, ok := pathID(w, r)
				if !ok {
					return
				}
				d.ID = id
			}
			ctx, setStep := recordStep(w, r)
			id, err := store.SaveSong(ctx, &d, identityOf(r).User)
			if err != nil {
				editorError(w, r, err)
				return
			}
			setStep()
			if lib != nil {
				// A new or changed MP3 name is linked right away, so the form shows "gefunden".
				lib.Scan(r.Context())
			}
			saved, err := store.GetSong(r.Context(), id)
			if err != nil {
				editorError(w, r, err)
				return
			}
			status := http.StatusOK
			if create {
				status = http.StatusCreated
			}
			writeJSON(w, status, saved)
		})
	}
	mux.HandleFunc("POST /api/songs", save(true))
	mux.HandleFunc("PUT /api/songs/{id}", save(false))

	mux.HandleFunc("DELETE /api/songs/{id}", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		ctx, setStep := recordStep(w, r)
		if err := store.DeleteSong(ctx, id, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /api/songs/bulk", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var req editor.BulkRequest
		if !readJSON(w, r, &req) {
			return
		}
		ctx, setStep := recordStep(w, r)
		n, err := store.BulkUpdate(ctx, req.IDs, req.Set, identityOf(r).User)
		if err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		writeJSON(w, http.StatusOK, map[string]int{"updated": n})
	}))

	mux.HandleFunc("POST /api/songs/bulk-delete", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var req editor.BulkRequest
		if !readJSON(w, r, &req) {
			return
		}
		ctx, setStep := recordStep(w, r)
		res, err := store.BulkDelete(ctx, req.IDs, identityOf(r).User)
		if err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		writeJSON(w, http.StatusOK, res)
	}))

	// Takes back a step of the signed-in user, also an undo itself (redo).
	mux.HandleFunc("POST /api/songs/undo", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Step int64 `json:"step"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		res, err := store.Undo(r.Context(), req.Step, identityOf(r).User)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("GET /api/persons", func(w http.ResponseWriter, r *http.Request) {
		list, err := store.ListPersons(r.Context())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	savePerson := func(create bool) http.HandlerFunc {
		return requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
			var p editor.PersonDetail
			if !readJSON(w, r, &p) {
				return
			}
			p.ID = 0
			if !create {
				id, ok := pathID(w, r)
				if !ok {
					return
				}
				p.ID = id
			}
			ctx, setStep := recordStep(w, r)
			id, err := store.SavePerson(ctx, &p, identityOf(r).User)
			if err != nil {
				editorError(w, r, err)
				return
			}
			setStep()
			p.ID = id
			status := http.StatusOK
			if create {
				status = http.StatusCreated
			}
			writeJSON(w, status, p)
		})
	}
	mux.HandleFunc("POST /api/persons", savePerson(true))
	mux.HandleFunc("PUT /api/persons/{id}", savePerson(false))
}

// recordStep lets the store record the change for undo; setStep then sends the id of the step in the header Undo-Step.
func recordStep(w http.ResponseWriter, r *http.Request) (ctx context.Context, setStep func()) {
	step := new(int64)
	return editor.WithStep(r.Context(), step), func() {
		if *step != 0 {
			w.Header().Set("Undo-Step", strconv.FormatInt(*step, 10))
		}
	}
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}
