package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/gcal"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

const (
	maxCalendarDays = 400
	signInTime      = 15 * time.Minute // to finish the sign-in with Google
	calendarReturn  = "/api/google/callback"
)

// registerCalendar adds the entries of the band's Google calendar. Substitutes do not get them, see substituteAPI.
func registerCalendar(mux *http.ServeMux, cfg Band) {
	mux.HandleFunc("GET /api/calendar", func(w http.ResponseWriter, r *http.Request) {
		answer := struct {
			Available bool         `json:"available"` // the server has a Google app, see bands.go
			Connected bool         `json:"connected"`
			Name      string       `json:"name"`
			Entries   []gcal.Entry `json:"entries"`
		}{Available: cfg.Calendar != nil, Entries: []gcal.Entry{}}
		if cfg.Calendar != nil {
			st, err := cfg.Calendar.Status(r.Context())
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			answer.Connected, answer.Name = st.Connected && st.Calendar != "", st.Name
		}
		if !answer.Connected {
			writeJSON(w, http.StatusOK, answer)
			return
		}
		q := r.URL.Query()
		from, err1 := time.Parse(time.DateOnly, q.Get("from"))
		to, err2 := time.Parse(time.DateOnly, q.Get("to"))
		if errors.Join(err1, err2) != nil || to.Before(from) || to.Sub(from) > maxCalendarDays*24*time.Hour {
			httpError(w, http.StatusBadRequest, msg.New("the date is missing or invalid (YYYY-MM-DD)"))
			return
		}
		var err error
		if answer.Entries, err = cfg.Calendar.Entries(r.Context(), q.Get("from"), q.Get("to")); err != nil {
			calendarError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, answer)
	})
}

func calendarError(w http.ResponseWriter, err error) { httpError(w, http.StatusBadGateway, err) }

// kickCalendar tells the calendar about every change in the band: gigs, setlists, people, undo. It finds out itself
// whether that concerns an entry.
func kickCalendar(next http.Handler, calendar *gcal.Sync) http.Handler {
	if calendar == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			calendar.Kick()
		}
	})
}

// signIns are the sign-ins with Google that have begun, by the secret Google sends back.
type signIns struct {
	mu   sync.Mutex
	open map[string]pendingSignIn
}

type pendingSignIn struct {
	band, user, redirect string
	until                time.Time
}

func (s *signIns) begin(in pendingSignIn) string {
	raw := make([]byte, 24)
	rand.Read(raw)
	state := base64.RawURLEncoding.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.open {
		if time.Now().After(v.until) {
			delete(s.open, k)
		}
	}
	in.until = time.Now().Add(signInTime)
	s.open[state] = in
	return state
}

// end returns a sign-in once.
func (s *signIns) end(state string) (pendingSignIn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.open[state]
	delete(s.open, state)
	return in, ok && time.Now().Before(in.until)
}

// registerCalendarAdmin connects the bands with their Google calendars, for administrators.
func registerCalendarAdmin(mux *http.ServeMux, reg *registry, admin func(http.HandlerFunc) http.HandlerFunc) {
	begun := &signIns{open: map[string]pendingSignIn{}}
	with := func(next func(w http.ResponseWriter, r *http.Request, b Band)) http.HandlerFunc {
		return admin(func(w http.ResponseWriter, r *http.Request) {
			b, ok := reg.find(r.PathValue("id"))
			if !ok || b.Calendar == nil {
				httpError(w, http.StatusNotFound, ErrNoBand)
				return
			}
			next(w, r, b)
		})
	}

	// The page of the app sends its own address, because behind a reverse proxy the server does not know it.
	mux.HandleFunc("POST /api/bands/{id}/calendar/connect", with(func(w http.ResponseWriter, r *http.Request, b Band) {
		var req struct{ Origin string }
		if !readJSON(w, r, &req) {
			return
		}
		u, err := url.Parse(req.Origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Scheme+"://"+u.Host != req.Origin {
			httpError(w, http.StatusBadRequest, msg.New("invalid data: {error}", "error", "origin"))
			return
		}
		redirect := req.Origin + calendarReturn
		state := begun.begin(pendingSignIn{band: b.ID, user: identityOf(r).User, redirect: redirect})
		writeJSON(w, http.StatusOK, map[string]string{"url": b.Calendar.SignInURL(state, redirect)})
	}))

	// Google leads the browser back here.
	mux.HandleFunc("GET "+calendarReturn, func(w http.ResponseWriter, r *http.Request) {
		result := func(text string) {
			http.Redirect(w, r, "/#/bands?calendar="+url.QueryEscape(text), http.StatusSeeOther)
		}
		q := r.URL.Query()
		in, ok := begun.end(q.Get("state"))
		b, found := reg.find(in.band)
		if !ok || !found || !identityOf(r).Can(RoleAdmin) || identityOf(r).User != in.user {
			result("expired")
			return
		}
		if q.Get("code") == "" { // "Cancel" at Google
			result("denied")
			return
		}
		if err := b.Calendar.Connect(context.WithoutCancel(r.Context()), q.Get("code"), in.redirect); err != nil {
			slog.Warn("connecting the Google calendar failed", "band", b.ID, "err", err)
			result("failed")
			return
		}
		slog.Info("Google calendar connected", "by", in.user, "band", b.ID)
		result(b.ID)
	})

	mux.HandleFunc("GET /api/bands/{id}/calendar/calendars", with(func(w http.ResponseWriter, r *http.Request, b Band) {
		list, err := b.Calendar.Calendars(r.Context())
		if err != nil {
			calendarError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	}))
	mux.HandleFunc("GET /api/bands/{id}/calendar/preview", with(func(w http.ResponseWriter, r *http.Request, b Band) {
		p, err := b.Calendar.Preview(r.Context(), r.URL.Query().Get("calendar"))
		if err != nil {
			calendarError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	}))
	mux.HandleFunc("PUT /api/bands/{id}/calendar", with(func(w http.ResponseWriter, r *http.Request, b Band) {
		var req struct {
			Calendar, Language string
			Invite             bool // send invitations for gigs that are confirmed already
		}
		if !readJSON(w, r, &req) {
			return
		}
		ctx := context.WithoutCancel(r.Context())
		if err := b.Calendar.Choose(ctx, req.Calendar, req.Language, req.Invite); err != nil {
			calendarError(w, err)
			return
		}
		slog.Info("Google calendar chosen", "by", identityOf(r).User, "band", b.ID)
		go b.Calendar.Now(ctx)
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/bands/{id}/calendar", with(func(w http.ResponseWriter, r *http.Request, b Band) {
		b.Calendar.Now(context.WithoutCancel(r.Context()))
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("DELETE /api/bands/{id}/calendar", with(func(w http.ResponseWriter, r *http.Request, b Band) {
		if err := b.Calendar.Disconnect(context.WithoutCancel(r.Context())); err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		slog.Info("Google calendar disconnected", "by", identityOf(r).User, "band", b.ID)
		w.WriteHeader(http.StatusNoContent)
	}))
}
