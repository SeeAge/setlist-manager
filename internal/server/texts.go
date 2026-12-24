package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/SeeAge/setlist-manager/internal/lyrics"
)

// registerTexts adds the API of the lyrics editor (#/lyrics). Reading is open to every
// signed-in user (the stage needs it), writing needs the role repertoire.
func registerTexts(mux *http.ServeMux, cfg Band) {
	if cfg.Texts == nil {
		return
	}
	texts := cfg.Texts

	textError := func(w http.ResponseWriter, err error) {
		switch {
		case errors.Is(err, lyrics.ErrNotFound):
			httpError(w, http.StatusNotFound, err)
		case errors.Is(err, lyrics.ErrConflict):
			httpError(w, http.StatusConflict, err)
		case errors.Is(err, lyrics.ErrDuplicate), errors.Is(err, lyrics.ErrTitle), errors.Is(err, lyrics.ErrColor):
			httpError(w, http.StatusBadRequest, err)
		default:
			httpError(w, http.StatusInternalServerError, err)
		}
	}
	textID := func(w http.ResponseWriter, r *http.Request) (int64, bool) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return 0, false
		}
		return id, true
	}

	mux.HandleFunc("GET /api/texts", func(w http.ResponseWriter, r *http.Request) {
		list, err := texts.List(r.Context())
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("GET /api/texts/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := textID(w, r)
		if !ok {
			return
		}
		t, err := texts.Get(r.Context(), id)
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, t)
	})

	type textBody struct {
		Title    string `json:"title"`
		HTML     string `json:"html"`
		Mode     string `json:"mode"`
		Revision int64  `json:"revision"`
	}

	mux.HandleFunc("POST /api/texts", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var body textBody
		if !readJSON(w, r, &body) {
			return
		}
		t, err := texts.Create(r.Context(), body.Title, body.HTML, body.Mode)
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, t)
	}))

	mux.HandleFunc("PUT /api/texts/{id}", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		id, ok := textID(w, r)
		if !ok {
			return
		}
		var body textBody
		if !readJSON(w, r, &body) {
			return
		}
		t, err := texts.Update(r.Context(), id, body.Title, body.HTML, body.Mode, body.Revision)
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))

	mux.HandleFunc("DELETE /api/texts/{id}", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		id, ok := textID(w, r)
		if !ok {
			return
		}
		if err := texts.Delete(r.Context(), id); err != nil {
			textError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("PUT /api/texts/{id}/songs", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		id, ok := textID(w, r)
		if !ok {
			return
		}
		var body struct {
			Arrangements []int64 `json:"arrangements"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		t, err := texts.SetSongs(r.Context(), id, body.Arrangements)
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))

	mux.HandleFunc("GET /api/colors", func(w http.ResponseWriter, r *http.Request) {
		c, err := texts.Colors(r.Context())
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	})

	mux.HandleFunc("PUT /api/colors", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var body lyrics.Colors
		if !readJSON(w, r, &body) {
			return
		}
		c, err := texts.SaveColors(r.Context(), body)
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	}))

	mux.HandleFunc("POST /api/texts/import", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		report, err := texts.ImportDocx(r.Context(), cfg.Lyrics.Dir())
		if err != nil {
			textError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, report)
	}))
}
