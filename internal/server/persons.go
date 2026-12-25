package server

import (
	"context"
	"net/http"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/msg"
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
		linked, err := linkedPersons(r.Context(), cfg)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		for i := range list {
			list[i].Deletable = list[i].Deletable && !linked[list[i].ID]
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
		if linked, err := linkedPersons(r.Context(), cfg); err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		} else if linked[id] {
			httpError(w, http.StatusBadRequest, msg.New("this person has a user account and cannot be deleted. Delete the user first."))
			return
		}
		ctx, setStep := recordStep(w, r)
		if err := store.DeletePerson(ctx, id, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		setStep()
		w.WriteHeader(http.StatusNoContent)
	}))
}

// linkedPersons returns the substitutes of the band that have a user account.
func linkedPersons(ctx context.Context, cfg Band) (map[int64]bool, error) {
	linked := map[int64]bool{}
	if cfg.accounts == nil {
		return linked, nil
	}
	users, err := cfg.accounts.List(ctx)
	for _, u := range users {
		if u.Band == cfg.ID && u.PersonID != 0 {
			linked[u.PersonID] = true
		}
	}
	return linked, err
}
