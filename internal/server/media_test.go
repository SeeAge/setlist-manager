package server

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

func TestMediaPlayerAPI(t *testing.T) {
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
	os.WriteFile(filepath.Join(root, "Black Velvet - Alannah Myles.mp3"), []byte("0123456789"), 0o644)
	lib := media.New(d, root, "")
	store, _ := setlist.NewStore(t.TempDir())
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: editor.NewStore(d), Lyrics: NewLyrics(t.TempDir(), nil), Settings: DefaultSettings(),
		Media: lib}},
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	if status, _ := call(t, srv, "buehne", "view", "POST", "/api/media/scan", ""); status != 403 {
		t.Fatalf("viewer scan: %d", status)
	}
	if status, rep := call(t, srv, "band", "pw", "POST", "/api/media/scan", ""); status != 200 || rep["linked"] != float64(1) {
		t.Fatalf("scan: %d %v", status, rep)
	}

	call(t, srv, "band", "pw", "POST", "/api/editor/setlists", `{"gig":{"date":"2026-12-21"}}`)
	body := `{"version":1,"name":"Probe","gig":{"date":"2026-12-21"},"present":[1,2,3,4],"substitutes":[],
		"sections":[{"kind":"set","name":"Set 1","entries":[{"arrangementId":3},{"arrangementId":1}]}]}`
	if status, res := call(t, srv, "band", "pw", "PUT", "/api/editor/setlists/1", body); status != 200 {
		t.Fatalf("save: %d %v", status, res)
	}
	_, sl := call(t, srv, "buehne", "view", "GET", "/api/setlists/e1", "")
	js := toJSON(sl)
	if !strings.Contains(js, `"audio":{"size":10,"url":"/api/media/100?v=`) || strings.Count(js, `"audio"`) != 1 {
		t.Fatalf("stage setlist without audio: %s", js)
	}
	url := sl["entries"].([]any)[1].(map[string]any)["audio"].(map[string]any)["url"].(string)

	// The player seeks with Range requests; viewers may listen.
	req := httptest.NewRequest("GET", srv.URL+url, nil)
	req.RequestURI = ""
	req.AddCookie(signIn(t, srv.Config.Handler, "buehne", "view"))
	req.Header.Set("Range", "bytes=2-5")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 206 || string(data) != "2345" || res.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("range: %d %q %s", res.StatusCode, data, res.Header.Get("Content-Type"))
	}
	if !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("versioned URL should be cacheable: %s", res.Header.Get("Cache-Control"))
	}
	if status, _ := call(t, srv, "buehne", "view", "GET", "/api/media/999", ""); status != 404 {
		t.Errorf("unknown id: %d", status)
	}

	// Song form: id of the linked file for the preview.
	_, song := call(t, srv, "band", "pw", "GET", "/api/songs/3", "")
	if song["audioId"] != float64(100) || song["audioLinked"] != true {
		t.Fatalf("song: %v", song)
	}
}
