package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/cloud"
	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/gcal"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// BandFiles creates, deletes and restores the folders of the bands. Deleting only puts a folder aside.
type BandFiles interface {
	// Create makes a band with an empty database. Its ID is made from the name and differs from every
	// ID used so far, deleted bands and inUse included: users and copies on devices belong to an ID.
	Create(ctx context.Context, name string, inUse []string) (Band, error)
	// Delete puts the folder of a closed band aside.
	Delete(ctx context.Context, id string) error
	// Open opens a band again after Delete has failed.
	Open(ctx context.Context, id string) (Band, error)
	Deleted(ctx context.Context) ([]DeletedBand, error)
	// Folder looks into a folder of the music folder all bands share, "." = the music folder itself.
	Folder(folder string) (MusicFolder, error)
	// Music is the music folder on the server, "" = none.
	Music() string
	// Choose makes a folder of the music folder the MP3 folder of the band, "" = none.
	Choose(ctx context.Context, b Band, folder string) error
	// Restore brings a deleted band back; ErrNoBand if folder is not one of Deleted.
	Restore(ctx context.Context, folder string) (Band, error)
}

// DeletedBand is a band that can be restored.
type DeletedBand struct {
	Folder    string `json:"folder"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	DeletedAt int64  `json:"deletedAt"` // Unix seconds
}

// MusicFolder is what lies directly in a folder of the music folder.
type MusicFolder struct {
	Folder  string   `json:"folder"` // with slashes, "." = the music folder itself
	Folders []string `json:"folders"`
	Files   int      `json:"files"` // audio files
}

var (
	ErrNoBand   = msg.New("this band does not exist")
	ErrNoFolder = msg.New("this folder does not exist")
)

// drainTime is how long deleting a band waits for its running requests.
const drainTime = 5 * time.Second

const maxBandName = 60

// managedBand is a band in the administration, with what would be lost by deleting it.
type managedBand struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	First    bool   `json:"first"` // cannot be deleted
	Songs    int    `json:"songs"`
	Setlists int    `json:"setlists"`
	Users    int    `json:"users"`
	Folder   string `json:"folder"`      // MP3 folder in the music folder, "" = none
	Outside  string `json:"otherFolder"` // MP3 folder in use that was not chosen in the app
	Import   bool   `json:"importing"`   // the MP3 folder is being taken over
	// Cloud is the sync with the Nextcloud; nil = no account set.
	Cloud *cloud.Status `json:"cloud,omitempty"`
	// Calendar is the connection with a Google calendar; nil = no access to Google set.
	Calendar *gcal.Status `json:"calendar,omitempty"`
	// Rehearsal is where the band rehearses, for the mileage log.
	Rehearsal editor.Rehearsal `json:"rehearsal"`
}

func cleanBandName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	switch {
	case name == "":
		return "", msg.New("please enter a name")
	case utf8.RuneCountInString(name) > maxBandName:
		return "", msg.New("the name may have at most {max} characters", "max", maxBandName)
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", msg.New("the name contains invalid characters")
	}
	return name, nil
}

// hasMusic reports whether there is a music folder to choose from. Without SV_HOST_MUSIC Docker mounts an empty one.
// A folder that cannot be read counts, so that choosing shows the error.
func hasMusic(files BandFiles) bool {
	if files.Music() == "" {
		return false
	}
	top, err := files.Folder(".")
	if err != nil {
		return !errors.Is(err, ErrNoFolder) && !errors.Is(err, fs.ErrNotExist)
	}
	return len(top.Folders) > 0 || top.Files > 0
}

// within reports whether p is the folder dir or lies in it.
func within(p, dir string) bool { return strings.HasPrefix(p+"/", dir+"/") }

// registerBandAdmin adds the administration of the bands, for admins only. It covers all bands, also those the
// admin may not open.
func registerBandAdmin(mux *http.ServeMux, reg *registry, cfg Config) {
	files := cfg.BandFiles
	var mu sync.Mutex // one change at a time

	admin := func(next http.HandlerFunc) http.HandlerFunc { return signedIn(requireRole(RoleAdmin, next)) }
	// change runs a change to its end, even if the browser goes away meanwhile.
	change := func(next func(ctx context.Context, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
		return admin(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			next(context.WithoutCancel(r.Context()), w, r)
		})
	}
	// nameFree answers the request with an error if another band than id has the name.
	nameFree := func(w http.ResponseWriter, name, id string) bool {
		for _, b := range reg.infos() {
			if b.ID != id && strings.EqualFold(b.Name, name) {
				httpError(w, http.StatusConflict, msg.New("there is already a band “{name}”", "name", b.Name))
				return false
			}
		}
		return true
	}
	readName := func(w http.ResponseWriter, r *http.Request, id string) (string, bool) {
		var req struct {
			Name string `json:"name"`
		}
		if !readJSON(w, r, &req) {
			return "", false
		}
		name, err := cleanBandName(req.Name)
		if err != nil {
			httpError(w, http.StatusBadRequest, err)
			return "", false
		}
		return name, nameFree(w, name, id)
	}
	usersByBand := func(ctx context.Context) (map[string]int, error) {
		n := map[string]int{}
		if cfg.Accounts == nil {
			return n, nil
		}
		users, err := cfg.Accounts.List(ctx)
		for _, u := range users {
			for _, band := range u.Bands {
				n[band]++
			}
		}
		return n, err
	}

	mux.HandleFunc("GET /api/bands/manage", admin(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		users, err := usersByBand(r.Context())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		bands := []managedBand{}
		for _, info := range reg.infos() {
			b, _ := reg.find(info.ID)
			m := managedBand{ID: b.ID, Name: b.Name, First: reg.isFirst(b.ID), Users: users[b.ID]}
			if err := b.Editor.DB().QueryRowContext(r.Context(), `SELECT (SELECT count(*) FROM song), (SELECT count(*) FROM setlist)`).Scan(&m.Songs, &m.Setlists); err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			if m.Folder, _, err = db.MediaFolder(r.Context(), b.Editor.DB()); err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			if m.Rehearsal, err = b.Editor.Rehearsal(r.Context()); err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			if b.Media != nil {
				if m.Folder == "" {
					m.Outside = b.Media.Root()
				}
				m.Import = b.Media.ImportState().Running
			}
			if b.Cloud != nil {
				st, err := b.Cloud.Status(r.Context())
				if err != nil {
					httpError(w, http.StatusInternalServerError, err)
					return
				}
				m.Cloud = &st
			}
			if b.Calendar != nil {
				st, err := b.Calendar.Status(r.Context())
				if err != nil {
					httpError(w, http.StatusInternalServerError, err)
					return
				}
				m.Calendar = &st
			}
			bands = append(bands, m)
		}
		deleted, err := files.Deleted(r.Context())
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"bands": bands, "deleted": deleted, "music": hasMusic(files)})
	}))

	folderError := func(w http.ResponseWriter, err error) {
		if errors.Is(err, ErrNoFolder) {
			httpError(w, http.StatusNotFound, err)
			return
		}
		httpError(w, http.StatusServiceUnavailable, msg.New("music folder not readable: {error}", "error", err))
	}
	mux.HandleFunc("GET /api/bands/folders", admin(func(w http.ResponseWriter, r *http.Request) {
		found, err := files.Folder(r.URL.Query().Get("in"))
		if err != nil {
			folderError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, found)
	}))
	mux.HandleFunc("PUT /api/bands/{id}/folder", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		b, ok := reg.find(r.PathValue("id"))
		if !ok {
			httpError(w, http.StatusNotFound, ErrNoBand)
			return
		}
		var req struct {
			Folder string `json:"folder"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		if err := files.Choose(ctx, b, req.Folder); err != nil {
			folderError(w, err)
			return
		}
		rep, _ := b.Media.Scan(ctx) // an error is shown in the state of the MP3s
		slog.Info("MP3 folder chosen", "by", identityOf(r).User, "band", b.ID, "folder", req.Folder)
		writeJSON(w, http.StatusOK, map[string]int{"files": rep.Files, "linked": rep.Linked})
	}))

	// The folder in the Nextcloud each band syncs its MP3s with.
	withCloud := func(w http.ResponseWriter, r *http.Request) (Band, bool) {
		b, ok := reg.find(r.PathValue("id"))
		if !ok || b.Cloud == nil {
			httpError(w, http.StatusNotFound, ErrNoBand)
			return b, false
		}
		return b, true
	}
	cloudError := func(w http.ResponseWriter, err error) {
		if errors.Is(err, cloud.ErrFolder) {
			httpError(w, http.StatusNotFound, ErrNoFolder)
			return
		}
		httpError(w, http.StatusBadGateway, err)
	}
	mux.HandleFunc("GET /api/bands/{id}/cloud/folders", admin(func(w http.ResponseWriter, r *http.Request) {
		b, ok := withCloud(w, r)
		if !ok {
			return
		}
		in := r.URL.Query().Get("in")
		names, n, err := b.Cloud.Folders(r.Context(), in)
		if err != nil {
			cloudError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, MusicFolder{Folder: in, Folders: names, Files: n})
	}))
	mux.HandleFunc("PUT /api/bands/{id}/cloud", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		b, ok := withCloud(w, r)
		if !ok {
			return
		}
		var req struct {
			Folder string `json:"folder"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		// Bands that share a folder would get each other's MP3s, and deleting one would delete it for all.
		for _, info := range reg.infos() {
			other, _ := reg.find(info.ID)
			if req.Folder == "" || other.ID == b.ID || other.Cloud == nil {
				continue
			}
			st, err := other.Cloud.Status(ctx)
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			if st.Folder != "" && (within(st.Folder, req.Folder) || within(req.Folder, st.Folder)) {
				httpError(w, http.StatusConflict, msg.New("“{name}” is synced with this folder already or with one that overlaps it", "name", other.Name))
				return
			}
		}
		if err := b.Cloud.SetFolder(ctx, req.Folder); err != nil {
			cloudError(w, err)
			return
		}
		slog.Info("folder in the Nextcloud chosen", "by", identityOf(r).User, "band", b.ID, "folder", req.Folder)
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/bands/{id}/cloud", admin(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := withCloud(w, r); ok {
			b.Cloud.Start()
			w.WriteHeader(http.StatusAccepted)
		}
	}))

	registerCalendarAdmin(mux, reg, admin)

	mux.HandleFunc("PUT /api/bands/{id}/rehearsal", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		b, ok := reg.find(r.PathValue("id"))
		if !ok {
			httpError(w, http.StatusNotFound, ErrNoBand)
			return
		}
		var req editor.Rehearsal
		if !readJSON(w, r, &req) {
			return
		}
		if err := b.Editor.SetRehearsal(ctx, req); err != nil {
			editorError(w, r, err)
			return
		}
		slog.Info("rehearsal room saved", "by", identityOf(r).User, "band", b.ID)
		w.WriteHeader(http.StatusNoContent)
	}))

	// Taking over the MP3 folder runs in the background, GET tells how far it is.
	mux.HandleFunc("POST /api/bands/{id}/import", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		b, ok := reg.find(r.PathValue("id"))
		if !ok || b.Media == nil {
			httpError(w, http.StatusNotFound, ErrNoBand)
			return
		}
		if err := b.Media.StartImport(files.Music()); err != nil {
			httpError(w, http.StatusBadRequest, err)
			return
		}
		slog.Info("taking over the MP3 folder", "by", identityOf(r).User, "band", b.ID, "dir", b.Media.Root())
		writeJSON(w, http.StatusAccepted, b.Media.ImportState())
	}))
	mux.HandleFunc("GET /api/bands/{id}/import", admin(func(w http.ResponseWriter, r *http.Request) {
		b, ok := reg.find(r.PathValue("id"))
		if !ok || b.Media == nil {
			httpError(w, http.StatusNotFound, ErrNoBand)
			return
		}
		writeJSON(w, http.StatusOK, b.Media.ImportState())
	}))

	mux.HandleFunc("POST /api/bands", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		name, ok := readName(w, r, "")
		if !ok {
			return
		}
		// Users of a band whose folder was removed by hand must not get into the new one.
		users, err := usersByBand(ctx)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		inUse := []string{}
		for id := range users {
			inUse = append(inUse, id)
		}
		for _, b := range reg.infos() {
			inUse = append(inUse, b.ID)
		}
		b, err := files.Create(ctx, name, inUse)
		if err == nil {
			err = reg.add(b)
		}
		if err != nil {
			httpError(w, http.StatusInternalServerError, msg.New("the band could not be created: {error}", "error", err))
			return
		}
		// Whoever creates a band wants to open it.
		if self := identityOf(r).id; self != 0 {
			if err := cfg.Accounts.AssignBand(ctx, self, b.ID); err != nil {
				slog.Warn("assigning the new band to its creator failed", "band", b.ID, "err", err)
			}
		}
		slog.Info("band created", "by", identityOf(r).User, "band", b.ID, "name", name)
		writeJSON(w, http.StatusCreated, map[string]string{"id": b.ID, "name": b.Name})
	}))

	mux.HandleFunc("PUT /api/bands/{id}", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		b, ok := reg.find(r.PathValue("id"))
		if !ok {
			httpError(w, http.StatusNotFound, ErrNoBand)
			return
		}
		name, ok := readName(w, r, b.ID)
		if !ok {
			return
		}
		if err := db.SetBandName(ctx, b.Editor.DB(), name); err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		reg.rename(b.ID, name)
		slog.Info("band renamed", "by", identityOf(r).User, "band", b.ID, "from", b.Name, "to", name)
		writeJSON(w, http.StatusOK, map[string]string{"id": b.ID, "name": name})
	}))

	// ?name= must be the current name, so nobody deletes a band by a slip or from an outdated page.
	mux.HandleFunc("DELETE /api/bands/{id}", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		b, ok := reg.find(r.PathValue("id"))
		switch {
		case !ok:
			httpError(w, http.StatusNotFound, ErrNoBand)
			return
		case reg.isFirst(b.ID):
			httpError(w, http.StatusBadRequest, msg.New("the first band cannot be deleted"))
			return
		case r.URL.Query().Get("name") != b.Name:
			httpError(w, http.StatusBadRequest, msg.New("to delete, please enter the name “{name}” exactly", "name", b.Name))
			return
		}
		reg.remove(b.ID, drainTime)
		err := b.close()
		if err == nil {
			err = files.Delete(ctx, b.ID)
		}
		if err != nil {
			again, openErr := files.Open(ctx, b.ID)
			if openErr == nil {
				openErr = reg.add(again)
			}
			httpError(w, http.StatusInternalServerError, msg.New("the band could not be deleted: {error}", "error", errors.Join(err, openErr)))
			return
		}
		slog.Info("band deleted", "by", identityOf(r).User, "band", b.ID, "name", b.Name)
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /api/bands/deleted/{folder}/restore", change(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		deleted, err := files.Deleted(ctx)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		for _, d := range deleted {
			if d.Folder == folder && !nameFree(w, d.Name, "") {
				return
			}
		}
		b, err := files.Restore(ctx, folder)
		if errors.Is(err, ErrNoBand) {
			httpError(w, http.StatusNotFound, err)
			return
		}
		if err == nil {
			err = reg.add(b)
		}
		if err != nil {
			httpError(w, http.StatusInternalServerError, msg.New("the band could not be restored: {error}", "error", err))
			return
		}
		slog.Info("band restored", "by", identityOf(r).User, "band", b.ID, "name", b.Name)
		writeJSON(w, http.StatusOK, map[string]string{"id": b.ID, "name": b.Name})
	}))
}
