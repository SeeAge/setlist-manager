package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/lyrics"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

// testBand is a band with the demo repertoire and one MP3 whose content is the band's ID.
func testBand(t *testing.T, id, name string) Band {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	db.LoadDemo(ctx, d)
	d.Exec(`INSERT INTO media_file(id, kind, legacy_ref) VALUES (100, 'audio', 'Black Velvet - Alannah Myles')`)
	d.Exec(`UPDATE arrangement SET audio_file_id = 100 WHERE id = 3`)
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "Black Velvet - Alannah Myles.mp3"), []byte(id), 0o644)
	lib := media.New(d, root, "")
	if _, err := lib.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	store, _ := setlist.NewStore(t.TempDir())
	texts := lyrics.NewStore(d)
	return Band{ID: id, Name: name, Store: store, Editor: editor.NewStore(d), Texts: texts,
		Lyrics: NewLyrics(t.TempDir(), texts), Media: lib}
}

func bandHandler(t *testing.T, bands ...Band) http.Handler {
	t.Helper()
	h, err := New(Config{Bands: bands, UI: fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// as sends a request as id (nil = no login configured, i.e. admin).
func as(h http.Handler, id *Identity, method, path, body string) (int, string) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if id != nil {
		req = withIdentity(req, *id)
	}
	rec := do(h, req)
	b, _ := io.ReadAll(rec.Body)
	return rec.Code, string(b)
}

func TestBandsAreSeparate(t *testing.T) {
	h := bandHandler(t, testBand(t, "first-band", "First Band"), testBand(t, "second-band", "Second Band"))

	if _, body := as(h, nil, "GET", "/api/bands", ""); body != `[{"id":"first-band","name":"First Band","base":""},{"id":"second-band","name":"Second Band","base":"/bands/second-band"}]`+"\n" {
		t.Fatalf("bands: %s", body)
	}
	// Written in one band, only visible there.
	if code, body := as(h, nil, "POST", "/bands/second-band/api/persons", `{"name":"Nur bei Band 2","isMember":true}`); code >= 300 {
		t.Fatalf("create person: %d %s", code, body)
	}
	if _, body := as(h, nil, "GET", "/bands/second-band/api/persons", ""); !strings.Contains(body, "Nur bei Band 2") {
		t.Fatalf("person missing in its band: %s", body)
	}
	if _, body := as(h, nil, "GET", "/api/persons", ""); strings.Contains(body, "Nur bei Band 2") {
		t.Fatal("person leaked into the other band")
	}
	// The same file ID leads to the MP3 of the band.
	if _, body := as(h, nil, "GET", "/api/media/100", ""); body != "first-band" {
		t.Fatalf("mp3 of the first band: %q", body)
	}
	if _, body := as(h, nil, "GET", "/bands/second-band/api/media/100", ""); body != "second-band" {
		t.Fatalf("mp3 of the second band: %q", body)
	}
	if code, _ := as(h, nil, "GET", "/bands/gibt-es-nicht/api/persons", ""); code != 404 {
		t.Fatalf("unknown band: %d", code)
	}
}

func TestStageAudioURLCarriesBand(t *testing.T) {
	h := bandHandler(t, testBand(t, "first-band", "First Band"), testBand(t, "second-band", "Second Band"))
	body := `{"name":"Test","gig":{"date":"2026-12-31"},"sections":[{"kind":"set","name":"Set 1","entries":[{"arrangementId":3}]}]}`
	for base, want := range map[string]string{"": `"url":"/api/media/100?v=`, "/bands/second-band": `"url":"/bands/second-band/api/media/100?v=`} {
		code, created := as(h, nil, "POST", base+"/api/editor/setlists", body)
		if code != 201 {
			t.Fatalf("create: %d %s", code, created)
		}
		_, list := as(h, nil, "GET", base+"/api/setlists", "")
		id := list[strings.LastIndex(list, `"id":"e`)+6:]
		id = id[:strings.Index(id, `"`)]
		if _, sl := as(h, nil, "GET", base+"/api/setlists/"+id, ""); !strings.Contains(sl, want) {
			t.Errorf("base %q: want %s in %s", base, want, sl)
		}
	}
}

func TestBandAccess(t *testing.T) {
	h := bandHandler(t, testBand(t, "first-band", "First Band"), testBand(t, "second-band", "Second Band"))
	member := &Identity{User: "sl", Roles: []string{RoleRepertoire, RoleSetlist}, Bands: []string{"second-band"}}
	none := &Identity{User: "x", Roles: []string{RoleViewer}, Bands: []string{}}
	admin := &Identity{User: "a", Roles: []string{RoleAdmin}, Bands: []string{"second-band"}}

	if _, body := as(h, member, "GET", "/api/bands", ""); strings.Contains(body, "first-band") || !strings.Contains(body, "second-band") {
		t.Fatalf("bands of a member: %s", body)
	}
	for _, c := range []struct {
		id           *Identity
		method, path string
		want         int
	}{
		{member, "GET", "/bands/second-band/api/repertoire", 200},
		{member, "GET", "/api/repertoire", 403},
		{member, "GET", "/api/setlists", 403},
		{member, "GET", "/api/media/100", 403},
		{member, "DELETE", "/api/songs/1", 403},
		{none, "GET", "/api/repertoire", 403},
		{none, "GET", "/bands/second-band/api/repertoire", 403},
		{admin, "GET", "/api/repertoire", 403},
		{admin, "DELETE", "/api/songs/1", 403},
		{admin, "GET", "/bands/second-band/api/repertoire", 200},
	} {
		if code, _ := as(h, c.id, c.method, c.path, ""); code != c.want {
			t.Errorf("%s %s %s: %d, want %d", c.id.User, c.method, c.path, code, c.want)
		}
	}
}

func TestRemovedBandWaitsForRequests(t *testing.T) {
	reg, err := newRegistry([]Band{testBand(t, "first-band", "First Band"), testBand(t, "second-band", "Second Band")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	started, release, removed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	reg.list[1].handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { close(started); <-release })
	go reg.serve("second-band", httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	<-started
	go func() { reg.remove("second-band", time.Minute); close(removed) }()
	select {
	case <-removed:
		t.Fatal("did not wait for the running request")
	case <-time.After(50 * time.Millisecond):
	}
	if reg.serve("second-band", httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil)) {
		t.Error("a band being removed still answers")
	}
	close(release)
	<-removed
}

func TestOnlyAdminsManageBands(t *testing.T) {
	bands := []Band{testBand(t, "first-band", "First Band"), testBand(t, "second-band", "Second Band")}
	h, err := New(Config{Bands: bands, BandFiles: noFiles{}, UI: fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	member := &Identity{User: "sl", Roles: []string{RoleRepertoire, RoleSetlist}, Bands: []string{"second-band"}}
	for _, c := range [][2]string{{"GET", "/api/bands/manage"}, {"POST", "/api/bands"}, {"PUT", "/api/bands/second-band"},
		{"DELETE", "/api/bands/second-band?name=Second+Band"}, {"POST", "/api/bands/deleted/x/restore"}} {
		if code, _ := as(h, member, c[0], c[1], `{"name":"X"}`); code != 403 {
			t.Errorf("%s %s as a member: %d", c[0], c[1], code)
		}
		if code, _ := as(h, &Identity{}, c[0], c[1], `{"name":"X"}`); code != 401 {
			t.Errorf("%s %s without login: %d", c[0], c[1], code)
		}
	}
}

type noFiles struct{ BandFiles }
