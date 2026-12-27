package server

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

// The exercises of a user (accounts/exercises.go): edited under /api/exercises, and for the Android app a band with a
// single setlist, which only this user has. Its ID is none that a band can have (bandID in bands.go).
const (
	ownID     = "~own"
	ownBase   = "/bands/" + ownID
	ownListID = "exercises"

	// Everybody with an account may upload exercises, so nobody shall be able to fill the disk.
	maxExercises = 500 << 20 // bytes per user
)

type exercises struct {
	store *accounts.Store
	dir   string
}

// newExercises returns nil if the server offers none.
func newExercises(cfg Config) *exercises {
	if cfg.Accounts == nil || cfg.ExercisesDir == "" {
		return nil
	}
	return &exercises{cfg.Accounts, cfg.ExercisesDir}
}

func (x *exercises) file(e accounts.Exercise) string {
	return filepath.Join(x.dir, strconv.FormatInt(e.ID, 10)+e.Ext)
}

// list returns the exercises of the user with the name to show; none without login.
func (x *exercises) list(ctx context.Context, id Identity) (string, []accounts.Exercise, error) {
	if id.id == 0 {
		return "", nil, nil
	}
	name, list, err := x.store.ExerciseList(ctx, id.id)
	if name == "" {
		name = accounts.DefaultListName
	}
	return name, list, err
}

func (x *exercises) removeFiles(list []accounts.Exercise) {
	for _, e := range list {
		if err := os.Remove(x.file(e)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("file of an exercise not deleted", "id", e.ID, "err", err)
		}
	}
}

// serveFile answers with the audio file, if it is one of the signed-in user. After an error nothing is written yet.
func (x *exercises) serveFile(w http.ResponseWriter, r *http.Request, id int64) error {
	e, err := x.store.Exercise(r.Context(), identityOf(r).id, id)
	if err != nil {
		return err
	}
	f, err := os.Open(x.file(e))
	if errors.Is(err, fs.ErrNotExist) {
		return accounts.ErrNoExercise
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", media.AudioExt[e.Ext])
	w.Header().Set("Cache-Control", "private, no-cache") // the next user of the browser must not get it from there
	http.ServeContent(w, r, "", info.ModTime(), f)
	return nil
}

// add stores an uploaded file under the title that its name gives.
func (x *exercises) add(ctx context.Context, user int64, name, listName string, w http.ResponseWriter, body io.ReadCloser) (accounts.Exercise, error) {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	e := accounts.Exercise{Ext: strings.ToLower(path.Ext(name)), Title: strings.TrimSuffix(name, path.Ext(name))}
	if media.AudioExt[e.Ext] == "" {
		return e, msg.New("“{name}” is not an audio file (MP3, M4A, AAC, OGG, OPUS, WAV, FLAC)", "name", name).Of(media.ErrInvalid)
	}
	_, list, err := x.store.ExerciseList(ctx, user)
	if err != nil {
		return e, err
	}
	left := int64(maxExercises)
	for _, other := range list {
		left -= other.Size
	}
	full := msg.New("there is no more room for your exercises (max. {max} MB in total)", "max", maxExercises>>20).Of(media.ErrInvalid)
	if left <= 0 {
		return e, full
	}
	if err := os.MkdirAll(x.dir, 0o755); err != nil {
		return e, err
	}
	tmp, err := os.CreateTemp(x.dir, ".upload-*")
	if err != nil {
		return e, err
	}
	defer os.Remove(tmp.Name()) // gone already if all went well
	e.Size, err = io.Copy(tmp, http.MaxBytesReader(w, body, min(maxAudioFile, left)))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge) && left < maxAudioFile:
		return e, full
	case err != nil:
		return e, err
	case e.Size == 0:
		return e, msg.New("the file “{name}” is empty", "name", name).Of(media.ErrInvalid)
	}
	err = x.store.AddExercise(ctx, user, &e, listName, func(id int64) error {
		return os.Rename(tmp.Name(), x.file(accounts.Exercise{ID: id, Ext: e.Ext}))
	})
	return e, err
}

func exerciseError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.Is(err, media.ErrInvalid) || errors.As(err, &tooLarge) {
		mediaError(w, err)
		return
	}
	accountError(w, err)
}

func registerExercises(mux *http.ServeMux, x *exercises) {
	// own lets in everybody with an account, and only to what belongs to it: administrators have no way to the others.
	own := func(next func(w http.ResponseWriter, r *http.Request, user int64) error) http.HandlerFunc {
		return signedIn(func(w http.ResponseWriter, r *http.Request) {
			user := identityOf(r).id
			if user == 0 {
				httpError(w, http.StatusBadRequest, msg.New("sign-in is switched off on this server"))
				return
			}
			if err := next(w, r, user); err != nil {
				exerciseError(w, err)
			}
		})
	}
	mux.HandleFunc("GET /api/exercises", own(func(w http.ResponseWriter, r *http.Request, user int64) error {
		name, list, err := x.store.ExerciseList(r.Context(), user)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"name": name, "exercises": list, "base": ownBase})
		}
		return err
	}))
	// The body is the file itself, as in POST /api/media/files. list = name for a list that has none yet.
	mux.HandleFunc("POST /api/exercises", own(func(w http.ResponseWriter, r *http.Request, user int64) error {
		e, err := x.add(r.Context(), user, r.URL.Query().Get("name"), r.URL.Query().Get("list"), w, r.Body)
		if err == nil {
			writeJSON(w, http.StatusCreated, e)
		}
		return err
	}))
	// Name of the list, order, or both.
	mux.HandleFunc("PUT /api/exercises", own(func(w http.ResponseWriter, r *http.Request, user int64) error {
		var in struct {
			Name *string `json:"name"`
			IDs  []int64 `json:"ids"`
		}
		if !readJSON(w, r, &in) {
			return nil
		}
		if in.Name != nil {
			if err := x.store.RenameExerciseList(r.Context(), user, *in.Name); err != nil {
				return err
			}
		}
		if err := x.store.OrderExercises(r.Context(), user, in.IDs); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}))
	mux.HandleFunc("PUT /api/exercises/{id}", own(func(w http.ResponseWriter, r *http.Request, user int64) error {
		var in struct {
			Title string `json:"title"`
		}
		id, ok := pathID(w, r)
		if !ok || !readJSON(w, r, &in) {
			return nil
		}
		if err := x.store.RenameExercise(r.Context(), user, id, in.Title); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}))
	mux.HandleFunc("DELETE /api/exercises/{id}", own(func(w http.ResponseWriter, r *http.Request, user int64) error {
		id, ok := pathID(w, r)
		if !ok {
			return nil
		}
		e, err := x.store.Exercise(r.Context(), user, id)
		if err != nil {
			return err
		}
		if err := x.store.DeleteExercise(r.Context(), user, id); err != nil {
			return err
		}
		x.removeFiles([]accounts.Exercise{e})
		w.WriteHeader(http.StatusNoContent)
		return nil
	}))

	// What the Android app reads of a band.
	mux.HandleFunc("GET "+ownBase+"/api/setlists", own(func(w http.ResponseWriter, r *http.Request, _ int64) error {
		name, list, err := x.list(r.Context(), identityOf(r))
		if err != nil {
			return err
		}
		out := []setlist.Summary{}
		if len(list) > 0 {
			out = append(out, setlist.Summary{ID: ownListID, Name: name})
		}
		writeJSON(w, http.StatusOK, out)
		return nil
	}))
	mux.HandleFunc("GET "+ownBase+"/api/setlists/"+ownListID, own(func(w http.ResponseWriter, r *http.Request, _ int64) error {
		name, list, err := x.list(r.Context(), identityOf(r))
		if err != nil {
			return err
		}
		sl := setlist.Setlist{ID: ownListID, Name: name, Entries: []setlist.Entry{}}
		for _, e := range list {
			sl.Entries = append(sl.Entries, setlist.Entry{SongName: e.Title,
				Audio: &setlist.Audio{URL: ownBase + "/api/media/" + strconv.FormatInt(e.ID, 10), Size: e.Size}})
		}
		writeJSON(w, http.StatusOK, sl)
		return nil
	}))
	mux.HandleFunc("GET "+ownBase+"/api/media/{id}", own(func(w http.ResponseWriter, r *http.Request, _ int64) error {
		id, ok := pathID(w, r)
		if !ok {
			return nil
		}
		return x.serveFile(w, r, id)
	}))
}
