package server

import (
	"net/http"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

// registerPersons adds the API of the page "People": view for everyone signed in, changes for repertoire (and admin).
func registerPersons(mux *http.ServeMux, cfg Band) {
	store := cfg.Editor
	mux.HandleFunc("GET /api/persons", func(w http.ResponseWriter, r *http.Request) {
		list, err := store.ListPersons(r.Context())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		if !identityOf(r).Can(RoleRepertoire) {
			for i := range list {
				list[i].Email = nil
			}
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

	mux.HandleFunc("DELETE /api/persons/{id}", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		ctx, setStep := recordStep(w, r)
		if err := store.DeletePerson(ctx, id, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		if cfg.accounts != nil {
			// Without the person, the account must not stay usable. Undo leaves it locked: that is up to an administrator.
			if err := cfg.accounts.LockSubstitute(r.Context(), cfg.ID, id); err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
