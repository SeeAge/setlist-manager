package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/cloud"
	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

func TestWithin(t *testing.T) {
	for _, c := range []struct {
		p, dir string
		want   bool
	}{{"Music/A", "Music", true}, {"Music", "Music", true}, {"Music", "Music/A", false}, {"Music 2", "Music", false}} {
		if got := within(c.p, c.dir); got != c.want {
			t.Errorf("%q in %q: %v", c.p, c.dir, got)
		}
	}
}

// The button on the audio page: for repertoire and admin, only for a band with a folder in the Nextcloud.
func TestStartSync(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	release := make(chan struct{})
	nc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release // the sync lasts until the test has looked at it
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(nc.Close)
	client, err := cloud.NewClient(nc.URL, "me", "app-pw")
	if err != nil {
		t.Fatal(err)
	}
	lib, songs := media.New(d, "", t.TempDir()), editor.NewStore(d)
	sync := cloud.NewSync(client, lib, songs)
	t.Cleanup(sync.Close)
	users := testAccounts(t)
	if _, err := users.EnsureEnvUser(ctx, "songs", accounts.User{Login: "songs", Bands: []string{"first-band"}, EditRepertoire: true}, "pw"); err != nil {
		t.Fatal(err)
	}
	store, _ := setlist.NewStore(t.TempDir())
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: songs, Lyrics: NewLyrics(t.TempDir(), nil), Media: lib, Cloud: sync}},
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}},
		Accounts: users, RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	get := func(user, pw, method, path string, want int) (out struct{ CanSync, Running bool }) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.AddCookie(signIn(t, h, user, pw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %s: %d %s, want %d", method, path, user, w.Code, w.Body, want)
		}
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if get("songs", "pw", "GET", "/api/media", 200).CanSync {
		t.Error("button without a folder")
	}
	if _, err := d.Exec(`INSERT INTO app_setting (key, value) VALUES ('cloud.folder', 'Music')`); err != nil {
		t.Fatal(err)
	}
	if !get("songs", "pw", "GET", "/api/media", 200).CanSync || get("buehne", "view", "GET", "/api/media", 200).CanSync {
		t.Error("the button is for repertoire only")
	}
	get("buehne", "view", "POST", "/api/media/sync", 403)
	get("buehne", "view", "GET", "/api/media/sync", 403)
	if !get("songs", "pw", "POST", "/api/media/sync", 202).Running || !get("songs", "pw", "GET", "/api/media/sync", 200).Running {
		t.Error("not running")
	}
	close(release)
}
