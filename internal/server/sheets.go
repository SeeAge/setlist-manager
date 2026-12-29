package server

import (
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/sheets"
)

// maxSheetFile limits one uploaded DOCX file or image (scanned sheets can be large).
const maxSheetFile = 30 << 20

// registerSheets adds the API for the sheets of the keyboarder (#/sheets, #/keyboard). Like the lyrics,
// everybody of the band reads, writing needs the role repertoire.
func registerSheets(mux *http.ServeMux, cfg Band) {
	if cfg.Sheets == nil {
		return
	}
	store := cfg.Sheets

	sheetError := func(w http.ResponseWriter, err error) {
		switch {
		case errors.Is(err, sheets.ErrNotFound):
			httpError(w, http.StatusNotFound, err)
		case errors.Is(err, sheets.ErrConflict):
			httpError(w, http.StatusConflict, err)
		case errors.Is(err, sheets.ErrDocx):
			httpError(w, http.StatusBadRequest, sheets.ErrDocx)
		case errors.Is(err, sheets.ErrDuplicate), errors.Is(err, sheets.ErrTitle), errors.Is(err, sheets.ErrPage), errors.Is(err, sheets.ErrKey), errors.Is(err, sheets.ErrImage):
			httpError(w, http.StatusBadRequest, err)
		default:
			httpError(w, http.StatusInternalServerError, err)
		}
	}
	// withID wraps handlers of /api/sheets/{id}….
	withID := func(next func(w http.ResponseWriter, r *http.Request, id int64)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id <= 0 {
				http.NotFound(w, r)
				return
			}
			next(w, r, id)
		}
	}
	reply := func(w http.ResponseWriter, status int, v any, err error) {
		if err != nil {
			sheetError(w, err)
			return
		}
		writeJSON(w, status, v)
	}

	mux.HandleFunc("GET /api/sheets", func(w http.ResponseWriter, r *http.Request) {
		list, err := store.List(r.Context())
		reply(w, http.StatusOK, list, err)
	})
	mux.HandleFunc("GET /api/sheets/{id}", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		x, err := store.Get(r.Context(), id)
		reply(w, http.StatusOK, x, err)
	}))
	mux.HandleFunc("GET /api/sheets/{id}/stage", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		x, err := store.ForStage(r.Context(), id)
		reply(w, http.StatusOK, x, err)
	}))

	type sheetBody struct {
		Title    string  `json:"title"`
		HTML     string  `json:"html"`
		Page     string  `json:"mode"`
		Key      *string `json:"key"` // missing = unchanged
		Revision int64   `json:"revision"`
	}
	mux.HandleFunc("POST /api/sheets", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var body sheetBody
		if !readJSON(w, r, &body) {
			return
		}
		x, err := store.Create(r.Context(), body.Title, body.HTML, body.Page)
		reply(w, http.StatusCreated, x, err)
	}))
	mux.HandleFunc("PUT /api/sheets/{id}", requireRole(RoleRepertoire, withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		var body sheetBody
		if !readJSON(w, r, &body) {
			return
		}
		x, err := store.Update(r.Context(), id, body.Title, body.HTML, body.Page, body.Key, body.Revision)
		reply(w, http.StatusOK, x, err)
	})))
	mux.HandleFunc("DELETE /api/sheets/{id}", requireRole(RoleRepertoire, withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		if err := store.Delete(r.Context(), id); err != nil {
			sheetError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})))
	mux.HandleFunc("PUT /api/sheets/{id}/songs", requireRole(RoleRepertoire, withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		var body struct {
			Arrangements []int64 `json:"arrangements"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		x, err := store.SetSongs(r.Context(), id, body.Arrangements)
		reply(w, http.StatusOK, x, err)
	})))

	// The background: of one sheet, or of all sheets of the band at once.
	setWhite := func(w http.ResponseWriter, r *http.Request, id int64) {
		var body struct {
			White bool `json:"white"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if err := store.SetWhite(r.Context(), id, body.White); err != nil {
			sheetError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	mux.HandleFunc("PUT /api/sheets/{id}/white", requireRole(RoleRepertoire, withID(setWhite)))
	mux.HandleFunc("PUT /api/sheets/white", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) { setWhite(w, r, 0) }))

	// One DOCX file per request, so the browser can show the progress and one bad file does not stop the others.
	mux.HandleFunc("POST /api/sheets/import", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		data, name, ok := uploadedFile(w, r)
		if !ok {
			return
		}
		res, err := store.ImportDocx(r.Context(), name, data)
		reply(w, http.StatusOK, res, err)
	}))
	// After the last file: links the new sheets to the songs with the same name.
	mux.HandleFunc("POST /api/sheets/link", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			IDs []int64 `json:"ids"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		n, err := store.Link(r.Context(), body.IDs)
		reply(w, http.StatusOK, map[string]int{"linked": n}, err)
	}))

	mux.HandleFunc("POST /api/sheet-images", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		data, _, ok := uploadedFile(w, r)
		if !ok {
			return
		}
		hash, err := store.AddImage(r.Context(), data)
		reply(w, http.StatusCreated, map[string]string{"hash": hash}, err)
	}))
	mux.HandleFunc("GET /api/sheet-images/{hash}", func(w http.ResponseWriter, r *http.Request) {
		mime, data, err := store.Image(r.Context(), r.PathValue("hash"))
		if err != nil {
			sheetError(w, err)
			return
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable") // the URL is the hash of the content
		w.Write(data)
	})
}

// uploadedFile reads the form field "file".
func uploadedFile(w http.ResponseWriter, r *http.Request) (data []byte, name string, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSheetFile+64<<10)
	file, header, err := r.FormFile("file")
	if err != nil {
		httpError(w, http.StatusBadRequest, msg.New("no file uploaded (max. {max} MB)", "max", 30))
		return nil, "", false
	}
	defer file.Close()
	if data, err = io.ReadAll(file); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return nil, "", false
	}
	return data, path.Base(strings.ReplaceAll(header.Filename, `\`, "/")), true
}
