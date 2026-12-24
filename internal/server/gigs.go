package server

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

// gigList is the answer of GET /api/gigs.
type gigList struct {
	Gigs    []editor.GigDetail `json:"gigs"`
	Persons []editor.GigPerson `json:"persons"`
}

// gigFor leaves out what the user may not see: fee and admission are for administrators.
func gigFor(r *http.Request, g editor.GigDetail) editor.GigDetail {
	if identityOf(r).Can(RoleAdmin) {
		return g
	}
	return g.WithoutTerms()
}

// registerGigs adds the gigs of the year. Substitutes get their own part of it, see substituteAPI.
func registerGigs(mux *http.ServeMux, store *editor.Store) {
	mux.HandleFunc("GET /api/gigs", func(w http.ResponseWriter, r *http.Request) {
		data, err := loadGigList(r.Context(), store)
		if err != nil {
			editorError(w, r, err)
			return
		}
		for i := range data.Gigs {
			data.Gigs[i] = gigFor(r, data.Gigs[i])
		}
		writeJSON(w, http.StatusOK, data)
	})

	mux.HandleFunc("POST /api/gigs", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		var g editor.GigDetail
		if !readJSON(w, r, &g) {
			return
		}
		created, err := store.CreateGig(r.Context(), new(gigFor(r, g)), identityOf(r).User)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, gigFor(r, *created))
	}))

	mux.HandleFunc("PUT /api/gigs/{id}", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var g editor.GigDetail
		if !readJSON(w, r, &g) {
			return
		}
		saved, err := store.SaveGig(r.Context(), id, &g, identityOf(r).Can(RoleAdmin), identityOf(r).User)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, gigFor(r, *saved))
	}))

	mux.HandleFunc("DELETE /api/gigs/{id}", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if err := store.DeleteGig(r.Context(), id, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

func loadGigList(ctx context.Context, store *editor.Store) (*gigList, error) {
	gigs, err := store.Gigs(ctx)
	if err != nil {
		return nil, err
	}
	persons, err := store.GigPersons(ctx)
	if err != nil {
		return nil, err
	}
	return &gigList{gigs, persons}, nil
}

// substituteGigs are the gigs a substitute is entered in, with the people who appear there.
func substituteGigs(ctx context.Context, store *editor.Store, person int64) (*gigList, error) {
	data, err := loadGigList(ctx, store)
	if err != nil {
		return nil, err
	}
	data.Gigs = slices.DeleteFunc(data.Gigs, func(g editor.GigDetail) bool { return !g.HasSubstitute(person) })
	named := map[int64]bool{}
	for i, g := range data.Gigs {
		data.Gigs[i] = g.ForSubstitute()
		for _, a := range g.Lineup {
			named[a.PersonID] = true
		}
		for _, s := range g.Substitutes {
			named[s.PersonID] = true
		}
	}
	data.Persons = slices.DeleteFunc(data.Persons, func(p editor.GigPerson) bool { return !named[p.ID] })
	return data, nil
}
