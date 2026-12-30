package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

// stageID marks setlists from the editor in the stage view ("e12"), next to uploaded CSVs.
const stagePrefix = "e"

func parseStageID(id string) (int64, bool) {
	rest, ok := strings.CutPrefix(id, stagePrefix)
	// Up to 10 digits as in isEditorSetlist (ui/js/core.js): the random ID of an uploaded CSV has 12 hex digits and can be "e12345678901".
	if !ok || len(rest) > 10 {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return n, err == nil && n > 0
}

func registerEditor(mux *http.ServeMux, cfg Band) {
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"identity": identityOf(r), "editor": cfg.Editor != nil})
	})
	if cfg.Editor == nil {
		return
	}
	store := cfg.Editor
	registerSongs(mux, store, cfg.Media)
	registerPersons(mux, cfg)
	registerGigs(mux, store)
	registerFees(mux, store)
	registerRecordings(mux, store, cfg.Media)
	registerTranspose(mux, cfg.Transpose)
	registerMarks(mux, store)

	mux.HandleFunc("GET /api/repertoire", func(w http.ResponseWriter, r *http.Request) {
		rep, err := editor.LoadRepertoire(r.Context(), store.DB())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	})

	mux.HandleFunc("GET /api/editor/setlists", func(w http.ResponseWriter, r *http.Request) {
		list, err := store.List(r.Context())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("GET /api/editor/setlists/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		sl, err := store.Get(r.Context(), id)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, sl)
	})

	mux.HandleFunc("POST /api/editor/setlists", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		var sl editor.Setlist
		var fields map[string]json.RawMessage
		if !readJSONBoth(w, r, &sl, &fields) {
			return
		}
		// Without an explicit padding a new setlist gets the configured default (7 %).
		if _, ok := fields["paddingPct"]; !ok {
			pct, err := store.DefaultPadding(r.Context())
			if err != nil {
				editorError(w, r, err)
				return
			}
			sl.PaddingPct = pct
		}
		id, err := store.Create(r.Context(), &sl, identityOf(r).User)
		if err != nil {
			editorError(w, r, err)
			return
		}
		created, err := store.Get(r.Context(), id)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, created)
	}))

	mux.HandleFunc("GET /api/editor/settings", func(w http.ResponseWriter, r *http.Request) {
		pct, err := store.DefaultPadding(r.Context())
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]float64{"paddingPct": pct})
	})

	// Font size per print version (percent), shared by everyone who prints.
	mux.HandleFunc("GET /api/print/sizes", func(w http.ResponseWriter, r *http.Request) {
		sizes, err := store.PrintSizes(r.Context())
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, sizes)
	})

	mux.HandleFunc("PUT /api/print/sizes", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Profile string `json:"profile"`
			Pct     int    `json:"pct"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		sizes, err := store.SetPrintSize(r.Context(), req.Profile, req.Pct)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, sizes)
	}))

	// Columns per print version, shared by everyone who prints.
	mux.HandleFunc("GET /api/print/columns", func(w http.ResponseWriter, r *http.Request) {
		columns, err := store.PrintColumns(r.Context())
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, columns)
	})

	mux.HandleFunc("PUT /api/print/columns", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Profile string   `json:"profile"`
			Columns []string `json:"columns"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		columns, err := store.SetPrintColumns(r.Context(), req.Profile, req.Columns)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, columns)
	}))

	// Column widths per print version, shared by everyone who prints.
	mux.HandleFunc("GET /api/print/widths", func(w http.ResponseWriter, r *http.Request) {
		widths, err := store.PrintWidths(r.Context())
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, widths)
	})

	mux.HandleFunc("PUT /api/print/widths", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Profile string             `json:"profile"`
			Widths  map[string]float64 `json:"widths"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		widths, err := store.SetPrintWidths(r.Context(), req.Profile, req.Widths)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, widths)
	}))

	// Columns per live view, shared by the whole band. The views read them with /api/settings,
	// so the choice is also there offline. The tables of the repertoire and the gigs keep theirs in the same place;
	// who may edit a table may choose its columns.
	mux.HandleFunc("PUT /api/stage/columns", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			View    string   `json:"view"`
			Columns []string `json:"columns"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		role := RoleSetlist
		if req.View == "repertoire" {
			role = RoleRepertoire
		}
		requireRole(role, func(w http.ResponseWriter, r *http.Request) {
			columns, err := store.SetStageColumns(r.Context(), req.View, req.Columns)
			if err != nil {
				editorError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, columns)
		})(w, r)
	})

	// Default padding for new setlists; existing setlists keep theirs.
	mux.HandleFunc("PUT /api/editor/settings", requireRole(RoleAdmin, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PaddingPct float64 `json:"paddingPct"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		if err := store.SetDefaultPadding(r.Context(), req.PaddingPct); err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"paddingPct": req.PaddingPct})
	}))

	mux.HandleFunc("PUT /api/editor/setlists/{id}", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var sl editor.Setlist
		if !readJSON(w, r, &sl) {
			return
		}
		version, err := store.Save(r.Context(), id, &sl, identityOf(r).User)
		if err != nil {
			editorError(w, r, err)
			return
		}
		saved, err := store.Get(r.Context(), id) // the name follows the gig
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"version": version, "name": saved.Name})
	}))

	mux.HandleFunc("DELETE /api/editor/setlists/{id}", requireRole(RoleSetlist, func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if err := store.Delete(r.Context(), id, identityOf(r).User); err != nil {
			editorError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// stageSummaries lists the editor setlists for the stage overview.
func stageSummaries(ctx context.Context, cfg Band) ([]setlist.Summary, error) {
	list, err := cfg.Editor.List(ctx)
	if err != nil {
		return nil, err
	}
	sheetCounts := map[int64]int{}
	if cfg.Sheets != nil {
		if sheetCounts, err = cfg.Sheets.CountBySetlist(ctx); err != nil {
			return nil, err
		}
	}
	gaps, err := stageGaps(ctx, cfg)
	if err != nil {
		return nil, err
	}
	out := make([]setlist.Summary, 0, len(list))
	for _, s := range list {
		t, _ := time.Parse("2006-01-02 15:04:05", s.UpdatedAt)
		out = append(out, setlist.Summary{ID: stagePrefix + strconv.FormatInt(s.ID, 10), Name: s.Name, Uploaded: t, Date: s.Date, SongCount: s.SongCount, SheetCount: sheetCounts[s.ID], Gaps: gaps[s.ID]})
	}
	return out, nil
}

// stageGaps finds the songs without lyrics, sheet or tempo for every editor setlist.
func stageGaps(ctx context.Context, cfg Band) (map[int64]*setlist.Gaps, error) {
	songs, err := cfg.Editor.StageArrangements(ctx)
	if err != nil {
		return nil, err
	}
	rep, err := editor.LoadRepertoire(ctx, cfg.Editor.DB())
	if err != nil {
		return nil, err
	}
	arr := make(map[int64]*editor.Arrangement, len(rep.Arrangements))
	files := make([]string, 0, len(rep.Arrangements))
	for i := range rep.Arrangements {
		a := &rep.Arrangements[i]
		arr[a.ID] = a
		if a.Lyrics != "" {
			files = append(files, a.Lyrics)
		}
	}
	noLyrics := map[string]bool{"": true}
	for _, f := range cfg.Lyrics.missingFiles(ctx, files) {
		noLyrics[f] = true
	}
	out := make(map[int64]*setlist.Gaps, len(songs))
	for id, ids := range songs {
		g := &setlist.Gaps{Lyrics: []string{}, Sheets: []string{}, BPM: []string{}}
		for _, n := range ids {
			a := arr[n]
			if a == nil || strings.HasPrefix(a.Title, "!") {
				continue
			}
			g.Songs++
			if noLyrics[a.Lyrics] {
				g.Lyrics = append(g.Lyrics, a.Title)
			}
			if len(a.Sheets) == 0 {
				g.Sheets = append(g.Sheets, a.Title)
			}
			if a.BPM <= 0 && a.Kind != "medley" { // fine for medleys
				g.BPM = append(g.BPM, a.Title)
			}
		}
		out[id] = g
	}
	return out, nil
}

// stageSetlist converts an editor setlist for the stage view. base is the URL prefix of the band
// for the links to its MP3s, which devices also use as the key of their offline copy.
func stageSetlist(ctx context.Context, store *editor.Store, id int64, base string) (setlist.Setlist, error) {
	sl, err := store.Get(ctx, id)
	if err != nil {
		return setlist.Setlist{}, err
	}
	rep, err := editor.LoadRepertoire(ctx, store.DB())
	if err != nil {
		return setlist.Setlist{}, err
	}
	t, _ := time.Parse("2006-01-02 15:04:05", sl.UpdatedAt)
	entries := editor.StageSetlist(sl, rep)
	for i := range entries {
		if a := entries[i].Audio; a != nil {
			a.URL = base + a.URL
		}
		for j := range entries[i].Recordings {
			entries[i].Recordings[j].URL = base + entries[i].Recordings[j].URL
		}
	}
	return setlist.Setlist{
		ID:            stagePrefix + strconv.FormatInt(id, 10),
		Name:          sl.Name,
		Uploaded:      t,
		Date:          sl.Gig.Date,
		Entries:       entries,
		MissingLyrics: []string{},
	}, nil
}

func requireRole(role string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !identityOf(r).Can(role) {
			httpError(w, http.StatusForbidden, msg.New("you do not have the right to do this ({role})", "role", role))
			return
		}
		next(w, r)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		httpError(w, http.StatusBadRequest, msg.New("invalid data: {error}", "error", err))
		return false
	}
	return true
}

// readJSONBoth decodes the body strictly into v and also into fields, to see which keys were sent.
func readJSONBoth(w http.ResponseWriter, r *http.Request, v any, fields *map[string]json.RawMessage) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		httpError(w, http.StatusBadRequest, msg.New("invalid data: {error}", "error", err))
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		httpError(w, http.StatusBadRequest, msg.New("invalid data: {error}", "error", err))
		return false
	}
	if err := json.Unmarshal(data, fields); err != nil {
		httpError(w, http.StatusBadRequest, msg.New("invalid data: {error}", "error", err))
		return false
	}
	return true
}

func editorError(w http.ResponseWriter, r *http.Request, err error) {
	var ve editor.ValidationError
	switch {
	case errors.Is(err, editor.ErrNotFound):
		httpError(w, http.StatusNotFound, err)
	case errors.Is(err, editor.ErrConflict), errors.Is(err, editor.ErrGigConflict), errors.Is(err, editor.ErrFeeConflict), errors.Is(err, editor.ErrSongConflict), errors.Is(err, editor.ErrStepConflict):
		httpError(w, http.StatusConflict, err)
	case errors.As(err, &ve):
		httpError(w, http.StatusBadRequest, err)
	default:
		httpError(w, http.StatusInternalServerError, err)
	}
}
