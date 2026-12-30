package server

import (
	"net/http"
	"strconv"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

// registerFees adds the fees and how they are split. Whoever may see the terms of the gigs sees them; to change them,
// the right to edit gigs is needed as well, just like for the terms.
func registerFees(mux *http.ServeMux, store *editor.Store) {
	mux.HandleFunc("GET /api/fees", requireRole(RoleTerms, func(w http.ResponseWriter, r *http.Request) {
		list, err := store.Fees(r.Context())
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	}))

	change := func(do func(w http.ResponseWriter, r *http.Request, gig int64) (*editor.Fee, error)) http.HandlerFunc {
		return requireRole(RoleTerms, requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
			gig, err := strconv.ParseInt(r.PathValue("gig"), 10, 64)
			if err != nil || gig <= 0 {
				http.NotFound(w, r)
				return
			}
			f, err := do(w, r, gig)
			if err != nil {
				editorError(w, r, err)
				return
			}
			if f != nil {
				writeJSON(w, http.StatusOK, f)
			}
		}))
	}
	mux.HandleFunc("PUT /api/fees/{gig}", change(func(w http.ResponseWriter, r *http.Request, gig int64) (*editor.Fee, error) {
		var req struct {
			editor.Fee
			NewLineup bool `json:"newLineup"` // share it out among those who are there now
		}
		if !readJSON(w, r, &req) {
			return nil, nil
		}
		return store.SaveFee(r.Context(), gig, &req.Fee, req.NewLineup, identityOf(r).User)
	}))
	mux.HandleFunc("DELETE /api/fees/{gig}", change(func(_ http.ResponseWriter, r *http.Request, gig int64) (*editor.Fee, error) {
		version, _ := strconv.Atoi(r.URL.Query().Get("version"))
		return store.DeleteFee(r.Context(), gig, version, identityOf(r).User)
	}))
}
