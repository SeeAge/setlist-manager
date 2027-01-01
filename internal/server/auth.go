package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Roles, as confirmed by the band: admin = everything in their bands, and the administration of users and bands, repertoire = songs, persons and
// lyrics, setlist = gigs and setlists, viewer = read only, stage and MP3s,
// substitute = only their own setlists and the recordings, see substitute.go.
const (
	RoleAdmin      = "admin"
	RoleRepertoire = "repertoire"
	RoleSetlist    = "setlist"
	RoleViewer     = "viewer"
	RoleSubstitute = "substitute"
	RoleTerms      = "terms" // sees fee and admission of the gigs, in addition to another role
)

const sessionCookie = "sv_session"

// Identity is the signed-in user of a request. The zero value is "nobody" and may do nothing.
type Identity struct {
	User  string   `json:"user"`
	Name  string   `json:"name,omitempty"`
	Roles []string `json:"roles"`
	// Bands are the IDs of the bands the user may open; admins get them assigned like everybody else.
	Bands []string `json:"bands,omitempty"`

	// allBands is set on a server without login, where everybody may open everything.
	allBands bool

	// person is the substitute (person.id in the database of the band) this account belongs to, 0 = none.
	person int64

	id int64 // accounts.User.ID, 0 without login
}

// CanOpen reports whether the identity may see the band.
func (id Identity) CanOpen(band string) bool {
	return id.allBands || slices.Contains(id.Bands, band)
}

// Can reports whether the identity has role (admin may do everything).
func (id Identity) Can(role string) bool {
	return slices.Contains(id.Roles, RoleAdmin) || slices.Contains(id.Roles, role)
}

func identityFor(u accounts.User) Identity {
	id := Identity{User: u.Login, Name: u.Name, Bands: u.Bands, id: u.ID}
	if u.Admin {
		id.Roles = []string{RoleAdmin}
		return id
	}
	if u.PersonID != 0 {
		id.Roles, id.person = []string{RoleSubstitute}, u.PersonID
		return id
	}
	id.Roles = []string{RoleViewer}
	if u.EditSetlists {
		id.Roles = append(id.Roles, RoleSetlist)
	}
	if u.EditRepertoire {
		id.Roles = append(id.Roles, RoleRepertoire)
	}
	if u.SeeTerms {
		id.Roles = append(id.Roles, RoleTerms)
	}
	return id
}

type identityKey struct{}

func withIdentity(r *http.Request, id Identity) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
}

// identityOf returns the user of the request, the zero Identity if nobody is signed in.
func identityOf(r *http.Request) Identity {
	id, _ := r.Context().Value(identityKey{}).(Identity)
	return id
}

// authenticate finds out who sends a request. It rejects nothing: the app files are public (the
// login page is one of them), all data goes through signedIn.
func authenticate(next http.Handler, cfg Config) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cfg.RequireLogin {
			if _, ok := r.Context().Value(identityKey{}).(Identity); !ok {
				r = withIdentity(r, Identity{User: "band", Roles: []string{RoleAdmin}, allBands: true})
			}
			next.ServeHTTP(w, r)
			return
		}
		if token := sessionToken(r); token != "" {
			u, renewed, ok, err := cfg.Accounts.Session(r.Context(), token)
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			if ok {
				if renewed {
					setSessionCookie(w, r, token)
				}
				r = withIdentity(r, identityFor(u))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// signedIn answers 401 unless a user is signed in; the app then shows the login.
func signedIn(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(identityOf(r).Roles) == 0 {
			httpError(w, http.StatusUnauthorized, msg.New("please sign in"))
			return
		}
		next(w, r)
	}
}

func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

// setSessionCookie stores the session on the device; an empty token removes it.
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	c := &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: int(accounts.SessionLifetime.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		// TLS ends at the reverse proxy. Without a header from it the page address (Origin) tells.
		// In the home network over http the cookie must work, too.
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || strings.HasPrefix(r.Header.Get("Origin"), "https://"),
	}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// SessionInfo tells the app who is signed in.
type SessionInfo struct {
	Identity Identity `json:"identity"`
	// LoginRequired is false on a server without password (local use); there is nobody to sign out then.
	LoginRequired bool    `json:"loginRequired"`
	Version       Version `json:"version"`
}

// registerAccounts adds login, logout, the own password, and the user administration for admins.
func registerAccounts(mux *http.ServeMux, cfg Config, reg *registry, own *exercises) {
	store := cfg.Accounts
	guard := newLoginGuard()
	// Checking a password is expensive on purpose; two at a time keep the NAS responsive under attack.
	slots := make(chan struct{}, 2)
	// Without login everybody is admin and there may be no admin account at all, so nobody can be locked
	// out. Once a password is set, EnsureEnvUser provides an admin.
	needAdmin := cfg.RequireLogin

	// checked runs a password check for key (IP or user), unless there were too many wrong ones.
	checked := func(w http.ResponseWriter, r *http.Request, key string, check func() error) error {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-r.Context().Done():
			return r.Context().Err()
		}
		if left, blocked := guard.blocked(key); blocked {
			tooManyAttempts(w, left)
			return errAnswered
		}
		err := check()
		if errors.Is(err, accounts.ErrLogin) {
			logFailedLogin(clientIP(r), guard.fail(key))
		} else if err == nil {
			guard.succeed(key)
		}
		return err
	}

	mux.HandleFunc("GET /api/session", signedIn(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, SessionInfo{Identity: identityOf(r), LoginRequired: cfg.RequireLogin, Version: cfg.Version})
	}))

	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		if !cfg.RequireLogin {
			httpError(w, http.StatusBadRequest, msg.New("sign-in is switched off on this server"))
			return
		}
		var req struct{ Login, Password string }
		if !readJSON(w, r, &req) {
			return
		}
		var user accounts.User
		var token string
		err := checked(w, r, guardKey(r), func() (err error) {
			user, token, err = store.Login(r.Context(), req.Login, req.Password)
			return err
		})
		if err != nil {
			accountError(w, err)
			return
		}
		if old := sessionToken(r); old != "" {
			if err := store.Logout(r.Context(), old); err != nil {
				slog.Warn("ending the previous session failed", "err", err)
			}
		}
		setSessionCookie(w, r, token)
		writeJSON(w, http.StatusOK, SessionInfo{Identity: identityFor(user), LoginRequired: true, Version: cfg.Version})
	})

	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		if token := sessionToken(r); token != "" {
			if err := store.Logout(r.Context(), token); err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
		}
		setSessionCookie(w, r, "")
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("PUT /api/session/password", signedIn(func(w http.ResponseWriter, r *http.Request) {
		id := identityOf(r)
		if id.id == 0 {
			httpError(w, http.StatusBadRequest, msg.New("sign-in is switched off on this server"))
			return
		}
		var req struct{ Current, Password string }
		if !readJSON(w, r, &req) {
			return
		}
		err := checked(w, r, "user:"+id.User, func() error {
			return store.ChangePassword(r.Context(), id.id, req.Current, req.Password, sessionToken(r))
		})
		if errors.Is(err, accounts.ErrLogin) { // not 401, the session is fine
			httpError(w, http.StatusBadRequest, msg.New("the current password is wrong"))
			return
		}
		if err != nil {
			accountError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	registerPlayerPassword(mux, store)

	admin := func(next http.HandlerFunc) http.HandlerFunc { return signedIn(requireRole(RoleAdmin, next)) }

	mux.HandleFunc("GET /api/users", admin(func(w http.ResponseWriter, r *http.Request) {
		users, err := store.List(r.Context())
		if err != nil {
			accountError(w, err)
			return
		}
		substitutes, err := substitutesByBand(r.Context(), reg, users)
		if err != nil {
			accountError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": users, "bands": reg.infos(), "substitutes": substitutes, "self": identityOf(r).id, "loginRequired": cfg.RequireLogin})
	}))

	save := func(create bool) http.HandlerFunc {
		return admin(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				accounts.User
				Password string `json:"password"` // empty when updating = unchanged
			}
			if !readJSON(w, r, &req) {
				return
			}
			u := req.User
			if !create {
				var ok bool
				if u.ID, ok = pathID(w, r); !ok {
					return
				}
			}
			if ok, err := bandsExist(r.Context(), store, reg, u); err != nil {
				accountError(w, err)
				return
			} else if !ok {
				httpError(w, http.StatusBadRequest, ErrNoBand)
				return
			}
			if !u.Admin && u.PersonID != 0 && len(u.Bands) == 1 { // the store refuses other numbers of bands
				if ok, err := isSubstitute(r.Context(), reg, u.Bands[0], u.PersonID); err != nil {
					accountError(w, err)
					return
				} else if !ok {
					httpError(w, http.StatusBadRequest, msg.New("this person is not a substitute of the band"))
					return
				}
			}
			var err error
			if create {
				err = store.Create(r.Context(), &u, req.Password)
			} else {
				keep := ""
				if self := identityOf(r).id; self != 0 && self == u.ID {
					if !u.Admin || !u.Active {
						httpError(w, http.StatusBadRequest, msg.New("you cannot take away your own administrator rights"))
						return
					}
					keep = sessionToken(r)
				}
				err = store.Update(r.Context(), &u, req.Password, keep, needAdmin)
			}
			if err != nil {
				accountError(w, err)
				return
			}
			slog.Info("user saved", "by", identityOf(r).User, "user", u.Login, "admin", u.Admin, "bands", u.Bands, "substitute", u.PersonID, "active", u.Active)
			writeJSON(w, http.StatusOK, u)
		})
	}
	mux.HandleFunc("POST /api/users", save(true))
	mux.HandleFunc("PUT /api/users/{id}", save(false))

	mux.HandleFunc("DELETE /api/users/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if id == identityOf(r).id {
			httpError(w, http.StatusBadRequest, msg.New("you cannot delete yourself"))
			return
		}
		_, exercises, err := store.ExerciseList(r.Context(), id)
		if err != nil {
			accountError(w, err)
			return
		}
		home, err := store.Home(r.Context(), id)
		if err != nil {
			accountError(w, err)
			return
		}
		if err := store.Delete(r.Context(), id, needAdmin); err != nil {
			accountError(w, err)
			return
		}
		if own != nil {
			own.removeFiles(exercises)
		}
		deleteMarksOf(context.WithoutCancel(r.Context()), reg, id)
		deleteLogbookOf(context.WithoutCancel(r.Context()), reg, id)
		forgetHome(r.Context(), cfg.Distances, home)
		slog.Info("user deleted", "by", identityOf(r).User, "id", id)
		w.WriteHeader(http.StatusNoContent)
	}))
}

// bandsExist reports whether all bands of u exist. Those the saved user already has count too: a deleted band
// stays assigned, so that its users are back when it is restored.
func bandsExist(ctx context.Context, store *accounts.Store, reg *registry, u accounts.User) (bool, error) {
	missing := slices.DeleteFunc(slices.Clone(u.Bands), func(b string) bool { _, ok := reg.find(b); return ok })
	if len(missing) == 0 {
		return true, nil
	}
	users, err := store.List(ctx)
	if err != nil {
		return false, err
	}
	for _, saved := range users {
		if saved.ID == u.ID {
			missing = slices.DeleteFunc(missing, func(b string) bool { return slices.Contains(saved.Bands, b) })
		}
	}
	return len(missing) == 0, nil
}

// errAnswered: the response has already been written.
var errAnswered = errors.New("answered")

func accountError(w http.ResponseWriter, err error) {
	var input accounts.InputError
	switch {
	case errors.Is(err, errAnswered):
	case errors.Is(err, accounts.ErrLogin):
		httpError(w, http.StatusUnauthorized, err)
	case errors.Is(err, accounts.ErrNotFound), errors.Is(err, accounts.ErrNoExercise):
		httpError(w, http.StatusNotFound, err)
	case errors.Is(err, accounts.ErrLastAdmin), errors.As(err, &input):
		httpError(w, http.StatusBadRequest, err)
	default:
		httpError(w, http.StatusInternalServerError, err)
	}
}
