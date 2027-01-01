package server

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

// substituteAPI is the part of a band's API for the account of a substitute: all recordings and their own
// passages to practice, and read-only the
// setlists of the gigs they are entered in, with the lyrics and sheets of those songs. Everything that
// is not listed here is refused, so a new route stays closed to them until somebody opens it.
func substituteAPI(cfg Band, full http.Handler) http.Handler {
	mux := http.NewServeMux()
	for _, pattern := range append([]string{
		"GET /api/me", "GET /api/settings", "GET /api/print/sizes", "GET /api/print/columns", "GET /api/print/widths",
		"GET /api/recordings", "GET /api/recordings/unassigned", "GET /api/transpose", "GET /api/media", "GET /api/media/{id}",
	}, markRoutes...) {
		mux.Handle(pattern, full)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpError(w, http.StatusForbidden, msg.New("substitutes have no access to this"))
	})
	if cfg.Editor == nil {
		return mux
	}

	// own passes on the setlists of the substitute.
	own := func(next func(w http.ResponseWriter, r *http.Request, ids map[int64]bool)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ids, err := cfg.Editor.SubstituteSetlists(r.Context(), identityOf(r).person)
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			next(w, r, ids)
		}
	}
	// onlyIf lets a request through if allowed says so. The answer does not tell whether there is something else.
	onlyIf := func(allowed func(r *http.Request, ids map[int64]bool) (bool, error)) http.HandlerFunc {
		return own(func(w http.ResponseWriter, r *http.Request, ids map[int64]bool) {
			ok, err := allowed(r, ids)
			switch {
			case err != nil:
				httpError(w, http.StatusInternalServerError, err)
			case !ok:
				http.NotFound(w, r)
			default:
				full.ServeHTTP(w, r)
			}
		})
	}

	mux.HandleFunc("GET /api/setlists", own(func(w http.ResponseWriter, r *http.Request, ids map[int64]bool) {
		list, err := stageSummaries(r.Context(), cfg)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, slices.DeleteFunc(list, func(s setlist.Summary) bool {
			id, ok := parseStageID(s.ID)
			return !ok || !ids[id]
		}))
	}))
	mux.HandleFunc("GET /api/setlists/{id}", onlyIf(func(r *http.Request, ids map[int64]bool) (bool, error) {
		id, ok := parseStageID(r.PathValue("id")) // uploaded CSV setlists know no substitutes
		return ok && ids[id], nil
	}))
	mux.HandleFunc("GET /api/gigs", func(w http.ResponseWriter, r *http.Request) {
		data, err := substituteGigs(r.Context(), cfg.Editor, identityOf(r).person)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, data)
	})
	mux.HandleFunc("GET /api/editor/setlists", own(func(w http.ResponseWriter, r *http.Request, ids map[int64]bool) {
		list, err := cfg.Editor.List(r.Context())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, slices.DeleteFunc(list, func(s editor.Summary) bool { return !ids[s.ID] }))
	}))
	mux.HandleFunc("GET /api/editor/setlists/{id}", own(func(w http.ResponseWriter, r *http.Request, ids map[int64]bool) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || !ids[id] {
			http.NotFound(w, r)
			return
		}
		sl, err := cfg.Editor.Get(r.Context(), id)
		if err != nil {
			editorError(w, r, err)
			return
		}
		sl.Gig.Notes = "" // internal, the editor does not show them
		writeJSON(w, http.StatusOK, sl)
	}))
	// What the editor and the print versions need to show these setlists, not the whole repertoire.
	mux.HandleFunc("GET /api/repertoire", own(func(w http.ResponseWriter, r *http.Request, ids map[int64]bool) {
		rep, err := substituteRepertoire(r.Context(), cfg.Editor, ids, identityOf(r).person)
		if err != nil {
			editorError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	}))
	mux.HandleFunc("GET /api/lyrics/{name}", onlyIf(func(r *http.Request, ids map[int64]bool) (bool, error) {
		name := strings.TrimSpace(r.PathValue("name"))
		return anySong(r.Context(), cfg.Editor, ids, func(a *editor.Arrangement) bool {
			return a.Lyrics != "" && strings.EqualFold(strings.TrimSpace(a.Lyrics), name) ||
				slices.ContainsFunc(a.LyricsTexts, func(l editor.LyricsRef) bool { return strings.EqualFold(strings.TrimSpace(l.Title), name) })
		})
	}))
	mux.HandleFunc("GET /api/sheets/{id}/stage", onlyIf(func(r *http.Request, ids map[int64]bool) (bool, error) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			return false, nil
		}
		return anySong(r.Context(), cfg.Editor, ids, func(a *editor.Arrangement) bool {
			return slices.ContainsFunc(a.Sheets, func(s editor.SheetRef) bool { return s.ID == id })
		})
	}))
	return mux
}

// substituteRepertoire is the repertoire cut down to the songs of the setlists and the people who appear in them.
// How well other substitutes know a song is left out.
func substituteRepertoire(ctx context.Context, store *editor.Store, setlists map[int64]bool, person int64) (*editor.Repertoire, error) {
	songs, persons := map[int64]bool{}, map[int64]bool{}
	for id := range setlists {
		sl, err := store.Get(ctx, id)
		if errors.Is(err, editor.ErrNotFound) {
			continue // deleted a moment ago
		}
		if err != nil {
			return nil, err
		}
		for _, s := range sl.Substitutes {
			persons[s.PersonID] = true
		}
		for _, sec := range sl.Sections {
			for _, e := range sec.Entries {
				songs[e.ArrangementID] = true
			}
		}
	}
	rep, err := editor.LoadRepertoire(ctx, store.DB())
	if err != nil {
		return nil, err
	}
	rep.Arrangements = slices.DeleteFunc(rep.Arrangements, func(a editor.Arrangement) bool { return !songs[a.ID] })
	own := strconv.FormatInt(person, 10)
	for i := range rep.Arrangements {
		a := &rep.Arrangements[i]
		for _, c := range a.Casts {
			for _, p := range c.Singers {
				persons[p] = true
			}
		}
		maps.DeleteFunc(a.Readiness, func(id, _ string) bool { return id != own })
	}
	rep.Persons = slices.DeleteFunc(rep.Persons, func(p editor.Person) bool { return !p.IsMember && !persons[p.ID] })
	rep.Transitions = slices.DeleteFunc(rep.Transitions, func(t [2]int64) bool { return !songs[t[0]] || !songs[t[1]] })
	return rep, nil
}

// anySong reports whether match is true for a song on stage in one of the setlists.
func anySong(ctx context.Context, store *editor.Store, setlists map[int64]bool, match func(a *editor.Arrangement) bool) (bool, error) {
	if len(setlists) == 0 {
		return false, nil
	}
	songs, err := store.StageArrangements(ctx)
	if err != nil {
		return false, err
	}
	wanted := map[int64]bool{}
	for id := range setlists {
		for _, a := range songs[id] {
			wanted[a] = true
		}
	}
	rep, err := editor.LoadRepertoire(ctx, store.DB())
	if err != nil {
		return false, err
	}
	for i := range rep.Arrangements {
		if a := &rep.Arrangements[i]; wanted[a.ID] && match(a) {
			return true, nil
		}
	}
	return false, nil
}

// substituteInfo is a person an account can be linked to.
type substituteInfo struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// substitutesByBand lists the substitutes of every band for the user administration, and whoever is linked to an
// account but has become a member of the band since.
func substitutesByBand(ctx context.Context, reg *registry, users []accounts.User) (map[string][]substituteInfo, error) {
	out := map[string][]substituteInfo{}
	for _, info := range reg.infos() {
		out[info.ID] = []substituteInfo{}
		b, ok := reg.find(info.ID)
		if !ok || b.Editor == nil {
			continue
		}
		persons, err := b.Editor.ListPersons(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range persons {
			linked := slices.ContainsFunc(users, func(u accounts.User) bool { return u.PersonID == p.ID && slices.Contains(u.Bands, info.ID) })
			if !p.IsMember || linked {
				out[info.ID] = append(out[info.ID], substituteInfo{ID: p.ID, Name: p.Name, Active: p.Active})
			}
		}
	}
	return out, nil
}

func isSubstitute(ctx context.Context, reg *registry, band string, person int64) (bool, error) {
	b, ok := reg.find(band)
	if !ok || b.Editor == nil {
		return false, nil
	}
	persons, err := b.Editor.ListPersons(ctx)
	return slices.ContainsFunc(persons, func(p editor.PersonDetail) bool { return p.ID == person && !p.IsMember }), err
}
