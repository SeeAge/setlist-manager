package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// BandInfo is a band as the app sees it in GET /api/bands.
type BandInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Base is the URL prefix of the band's API: "" for the first band, else "/bands/<id>".
	Base string `json:"base"`
}

// openBand is a band in use. Each band has a handler of its own, so a request can only ever reach
// the database of its band.
type openBand struct {
	Band
	handler http.Handler
	active  sync.WaitGroup // requests being answered
}

// registry holds the bands in use, the first band first. Admins add, rename and delete bands while the server runs.
type registry struct {
	mu       sync.RWMutex
	list     []*openBand
	accounts *accounts.Store // nil = no user administration
}

func newRegistry(bands []Band, users *accounts.Store) (*registry, error) {
	if len(bands) == 0 {
		return nil, errors.New("no band set up")
	}
	reg := &registry{accounts: users}
	for _, b := range bands {
		if err := reg.add(b); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// add puts a band into use, the first one without URL prefix.
func (reg *registry) add(b Band) error {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	for _, o := range reg.list {
		if o.ID == b.ID {
			return fmt.Errorf("there are two bands %q", b.ID)
		}
	}
	b.base, b.accounts = "", reg.accounts
	if len(reg.list) > 0 {
		b.base = "/bands/" + b.ID
	}
	if b.Editor != nil {
		b.Editor.SetBand(b.Name)
	}
	api := bandAPI(b)
	reg.list = append(reg.list, &openBand{Band: b, handler: http.StripPrefix(b.base, bandOnly(b.ID, api, substituteAPI(b, api)))})
	return nil
}

func (reg *registry) infos() []BandInfo {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	infos := make([]BandInfo, len(reg.list))
	for i, b := range reg.list {
		infos[i] = BandInfo{ID: b.ID, Name: b.Name, Base: b.base}
	}
	return infos
}

// find returns a copy of the band.
func (reg *registry) find(id string) (Band, bool) {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	for _, b := range reg.list {
		if b.ID == id {
			return b.Band, true
		}
	}
	return Band{}, false
}

// name is the current name of a band, it can change while the band is in use.
func (reg *registry) name(id string) string {
	b, _ := reg.find(id)
	return b.Name
}

func (reg *registry) isFirst(id string) bool {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return reg.list[0].ID == id
}

func (reg *registry) rename(id, name string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	for _, b := range reg.list {
		if b.ID == id {
			b.Name = name
			if b.Editor != nil {
				b.Editor.SetBand(name)
			}
		}
	}
}

// remove takes a band out of use and waits for its running requests, at most for the given time
// (somebody may be listening to a long MP3).
func (reg *registry) remove(id string, wait time.Duration) {
	reg.mu.Lock()
	var gone *openBand
	for i, b := range reg.list {
		if b.ID == id {
			gone = b
			reg.list = append(reg.list[:i:i], reg.list[i+1:]...)
			break
		}
	}
	reg.mu.Unlock()
	if gone == nil {
		return
	}
	idle := make(chan struct{})
	go func() { gone.active.Wait(); close(idle) }()
	select {
	case <-idle:
	case <-time.After(wait):
	}
}

// use returns the band id and keeps it open until done is called; ok is false if there is no such band.
func (reg *registry) use(id string) (band *openBand, done func(), ok bool) {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	for _, b := range reg.list {
		if b.ID == id {
			b.active.Add(1)
			return b, b.active.Done, true
		}
	}
	return nil, nil, false
}

// serve answers a request to the API of the band id; false if there is no such band.
func (reg *registry) serve(id string, w http.ResponseWriter, r *http.Request) bool {
	band, done, ok := reg.use(id)
	if !ok {
		return false
	}
	defer done()
	band.handler.ServeHTTP(w, r)
	return true
}

// registerBands mounts the API of every band and the list of bands the user may open.
func registerBands(mux *http.ServeMux, reg *registry, own *exercises) {
	first := reg.infos()[0].ID
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { reg.serve(first, w, r) })
	mux.HandleFunc("GET /api/bands", signedIn(func(w http.ResponseWriter, r *http.Request) {
		id := identityOf(r)
		list := []BandInfo{}
		for _, b := range reg.infos() {
			if id.CanOpen(b.ID) {
				list = append(list, b)
			}
		}
		// Only for players that ask for it: the exercises are no band to edit.
		if own != nil && r.URL.Query().Get("own") == "1" {
			name, exercises, err := own.list(r.Context(), id)
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			if len(exercises) > 0 {
				list = append(list, BandInfo{ID: ownID, Name: name, Base: ownBase})
			}
		}
		writeJSON(w, http.StatusOK, list)
	}))
	mux.HandleFunc("/bands/", func(w http.ResponseWriter, r *http.Request) {
		id, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bands/"), "/")
		if strings.HasPrefix(rest, "api/") && id != first && reg.serve(id, w, r) {
			return
		}
		// Without this an unknown band would get the start page of the app instead of an error.
		httpError(w, http.StatusNotFound, msg.New("there is no band “{id}”", "id", id))
	})
}

// bandOnly lets in the users of the band; accounts of substitutes only get to their part of the API.
func bandOnly(band string, next, substitutes http.Handler) http.Handler {
	return signedIn(func(w http.ResponseWriter, r *http.Request) {
		if !identityOf(r).CanOpen(band) {
			httpError(w, http.StatusForbidden, msg.New("you have no access to this band"))
			return
		}
		if identityOf(r).Can(RoleSubstitute) && !identityOf(r).Can(RoleAdmin) {
			substitutes.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
