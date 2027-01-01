package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/server"
)

func TestIDFromName(t *testing.T) {
	for name, want := range map[string]string{
		"Second Band": "second-band", "Die Ärzte & Co.": "die-aerzte-co", "  AC/DC!": "ac-dc", "Beyoncé": "beyonce",
		"東京": "band", "Aux": "band-aux", "COM1": "band-com1", strings.Repeat("a", 60): strings.Repeat("a", maxBandID),
	} {
		got := idFromName(name)
		if got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
		if !bandID.MatchString(got) {
			t.Errorf("%q: invalid ID %q", name, got)
		}
	}
}

// bandServer runs the server with the first band and real folders.
type bandServer struct {
	t     *testing.T
	h     http.Handler
	dir   string
	music musicFolder
	users *accounts.Store
}

func newBandServer(t *testing.T) *bandServer {
	t.Helper()
	ctx := t.Context()
	s := &bandServer{t: t, dir: filepath.Join(t.TempDir(), "bands"), music: musicFolder{t.TempDir()}}
	first, err := openBand(ctx, filesOf(s.dir, defaultBandID), s.music, true)
	if err != nil {
		t.Fatal(err)
	}
	if s.users, err = accounts.Open(ctx, filepath.Join(t.TempDir(), "users.sqlite")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.users.Close() })
	s.h, err = server.New(server.Config{Bands: []server.Band{first}, Accounts: s.users,
		BandFiles: &bandFolders{ctx: ctx, dir: s.dir, first: defaultBandID, music: s.music},
		UI:        fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // closes all databases, so Windows can remove the folder
		for _, b := range s.manage().Bands {
			if b.ID != defaultBandID {
				s.do("DELETE", "/api/bands/"+b.ID+"?name="+url.QueryEscape(b.Name), "")
			}
		}
		first.Close()
	})
	return s
}

func (s *bandServer) do(method, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec.Code, rec.Body.String()
}

func (s *bandServer) want(code int, method, path, body string) string {
	s.t.Helper()
	got, answer := s.do(method, path, body)
	if got != code {
		s.t.Fatalf("%s %s: %d %s, want %d", method, path, got, answer, code)
	}
	return answer
}

type managed struct {
	Bands []struct {
		ID, Name               string
		First                  bool
		Songs, Setlists, Users int
	}
	Deleted []server.DeletedBand
}

func (s *bandServer) manage() (m managed) {
	s.t.Helper()
	if err := json.Unmarshal([]byte(s.want(200, "GET", "/api/bands/manage", "")), &m); err != nil {
		s.t.Fatal(err)
	}
	return m
}

func TestCreateRenameDeleteRestoreBand(t *testing.T) {
	s := newBandServer(t)

	// Create: usable at once, empty, name kept in its database.
	if got := s.want(201, "POST", "/api/bands", `{"name":"  Die  Ärzte "}`); !strings.Contains(got, `"id":"die-aerzte","name":"Die Ärzte"`) {
		t.Fatalf("created: %s", got)
	}
	const api = "/bands/die-aerzte/api"
	s.want(201, "POST", api+"/persons", `{"name":"Farin","isMember":true}`)
	if got := s.want(200, "GET", "/api/persons", ""); strings.Contains(got, "Farin") {
		t.Fatal("person leaked into the first band")
	}
	for _, bad := range []string{`{"name":" "}`, `{"name":"` + strings.Repeat("x", 61) + `"}`} {
		s.want(400, "POST", "/api/bands", bad)
	}
	s.want(409, "POST", "/api/bands", `{"name":"die ärzte"}`)

	// Rename: ID and data stay, survives a restart. The names of the setlists follow.
	s.want(201, "POST", api+"/editor/setlists", `{"gig":{"date":"2026-12-21","venue":"Springfield"}}`)
	s.want(200, "PUT", "/api/bands/die-aerzte", `{"name":"Die Toten Ärzte"}`)
	s.want(200, "PUT", "/api/bands/die-aerzte", `{"name":"Die toten Ärzte"}`) // only the case
	if got := s.want(200, "GET", api+"/editor/setlists", ""); !strings.Contains(got, `"name":"Die toten Ärzte - 26-12-21 - Springfield"`) {
		t.Fatalf("setlists after renaming: %s", got)
	}
	s.want(200, "PUT", "/api/bands/first-band", `{"name":"Loud"}`)
	s.want(409, "PUT", "/api/bands/first-band", `{"name":"Die Toten Ärzte"}`)
	s.want(404, "PUT", "/api/bands/gibt-es-nicht", `{"name":"X"}`)
	if got := s.want(200, "GET", "/api/bands", ""); !strings.Contains(got, `"name":"Loud"`) || !strings.Contains(got, `"name":"Die toten Ärzte","base":"/bands/die-aerzte"`) {
		t.Fatalf("after renaming: %s", got)
	}

	// Delete: only with the right name, never the first band; the folder is put aside.
	if err := s.users.Create(t.Context(), &accounts.User{Login: "bela", Active: true, Bands: []string{"die-aerzte"}}, "geheim-geheim"); err != nil {
		t.Fatal(err)
	}
	if m := s.manage(); len(m.Bands) != 2 || !m.Bands[0].First || m.Bands[0].Songs == 0 || m.Bands[1].First || m.Bands[1].Users != 1 || len(m.Deleted) != 0 {
		t.Fatalf("manage: %+v", m)
	}
	del := "/api/bands/die-aerzte?name=" + url.QueryEscape("Die toten Ärzte")
	s.want(400, "DELETE", "/api/bands/die-aerzte", "")
	s.want(400, "DELETE", "/api/bands/die-aerzte?name=falsch", "")
	s.want(400, "DELETE", "/api/bands/first-band?name=Loud", "")
	s.want(204, "DELETE", del, "")
	s.want(404, "DELETE", del, "")
	s.want(404, "GET", api+"/persons", "")
	if there, _ := exists(filepath.Join(s.dir, "die-aerzte")); there {
		t.Fatal("folder still there")
	}
	if got := findBands(s.dir); len(got) != 1 || got[0].id != defaultBandID {
		t.Fatalf("deleted band would come back at the next start: %+v", got)
	}
	deleted := s.manage().Deleted
	if len(deleted) != 1 || deleted[0].ID != "die-aerzte" || deleted[0].Name != "Die toten Ärzte" || deleted[0].DeletedAt == 0 {
		t.Fatalf("deleted: %+v", deleted)
	}

	// A new band of the same name must not get the users and device copies of the deleted one.
	if got := s.want(201, "POST", "/api/bands", `{"name":"Die Ärzte"}`); !strings.Contains(got, `"id":"die-aerzte-2"`) {
		t.Fatalf("ID used again: %s", got)
	}

	// Restore brings the data back.
	s.want(404, "POST", "/api/bands/deleted/..%2Ffirst-band/restore", "")
	restore := "/api/bands/deleted/" + deleted[0].Folder + "/restore"
	s.want(200, "PUT", "/api/bands/die-aerzte-2", `{"name":"Die toten Ärzte"}`)
	s.want(409, "POST", restore, "")
	s.want(200, "PUT", "/api/bands/die-aerzte-2", `{"name":"Andere"}`)
	s.want(200, "POST", restore, "")
	if got := s.want(200, "GET", api+"/persons", ""); !strings.Contains(got, "Farin") {
		t.Fatalf("data after restoring: %s", got)
	}
	if m := s.manage(); len(m.Bands) != 3 || len(m.Deleted) != 0 {
		t.Fatalf("after restoring: %+v", m)
	}
}

func TestBandStaysInUseWhenDeletingFails(t *testing.T) {
	s := newBandServer(t)
	s.want(201, "POST", "/api/bands", `{"name":"Test"}`)
	// Another program has the database open.
	other, err := db.Connect(filepath.Join(s.dir, "test", "setlist.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.BandName(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	s.want(500, "DELETE", "/api/bands/test?name=Test", "")
	s.want(200, "GET", "/bands/test/api/persons", "")
	other.Close()
	s.want(204, "DELETE", "/api/bands/test?name=Test", "")
}

func TestCreateSkipsUnusedFolder(t *testing.T) {
	s := newBandServer(t)
	os.MkdirAll(filepath.Join(s.dir, "test"), 0o755) // e.g. a band with a damaged database
	if got := s.want(201, "POST", "/api/bands", `{"name":"Test"}`); !strings.Contains(got, `"id":"test-2"`) {
		t.Fatal(got)
	}
}
