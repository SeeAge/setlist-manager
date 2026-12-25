package server

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

// markRoutes are open to substitutes, too: everybody only sees and changes their own passages.
var markRoutes = []string{"GET /api/practice/marks", "POST /api/practice/marks", "PUT /api/practice/marks/{id}", "DELETE /api/practice/marks/{id}"}

// registerMarks adds the passages people practice in a loop.
func registerMarks(mux *http.ServeMux, store *editor.Store) {
	mux.HandleFunc(markRoutes[0], func(w http.ResponseWriter, r *http.Request) {
		list, err := store.Marks(r.Context(), identityOf(r).id)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})
	mux.HandleFunc(markRoutes[1], func(w http.ResponseWriter, r *http.Request) {
		var m editor.PracticeMark
		if !readJSON(w, r, &m) {
			return
		}
		if err := store.AddMark(r.Context(), identityOf(r).id, &m); err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, m)
	})
	mux.HandleFunc(markRoutes[2], func(w http.ResponseWriter, r *http.Request) {
		var m editor.PracticeMark
		id, ok := pathID(w, r)
		if !ok || !readJSON(w, r, &m) {
			return
		}
		m.ID = id
		if err := store.UpdateMark(r.Context(), identityOf(r).id, &m); err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, m)
	})
	mux.HandleFunc(markRoutes[3], func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := store.DeleteMark(r.Context(), identityOf(r).id, id); err != nil {
			editorError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// deleteMarksOf removes the passages of a deleted user from all bands.
func deleteMarksOf(ctx context.Context, reg *registry, user int64) {
	for _, info := range reg.infos() {
		b, done, ok := reg.use(info.ID)
		if !ok {
			continue
		}
		if b.Editor != nil {
			if err := b.Editor.DeleteMarksOf(ctx, user); err != nil {
				slog.Warn("passages of a deleted user not removed", "band", info.ID, "err", err)
			}
		}
		done()
	}
}
