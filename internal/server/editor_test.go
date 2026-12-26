package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/lyrics"
	"github.com/SeeAge/setlist-manager/internal/setlist"
	"github.com/SeeAge/setlist-manager/internal/sheets"
)

func newEditorServer(t *testing.T) *httptest.Server {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := db.LoadDemo(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	store, _ := setlist.NewStore(t.TempDir())
	texts := lyrics.NewStore(d)
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: editor.NewStore(d), Texts: texts, Sheets: sheets.NewStore(d), Lyrics: NewLyrics(t.TempDir(), texts)}},
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func call(t *testing.T, srv *httptest.Server, user, pass, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, srv.URL+path, strings.NewReader(body))
	req.RequestURI = ""
	req.AddCookie(signIn(t, srv.Config.Handler, user, pass))
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// The random ID of an uploaded CSV can look like that of a setlist from the editor.
func TestUploadedSetlistWithEditorLikeID(t *testing.T) {
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	dir := t.TempDir()
	const id = "e12345678901"
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(`{"id":"`+id+`","name":"Gig","entries":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	store, _ := setlist.NewStore(dir)
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: editor.NewStore(d), Lyrics: NewLyrics(t.TempDir(), nil)}},
		UI: fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		method string
		want   int
	}{{"GET", 200}, {"DELETE", 204}, {"GET", 404}} {
		if rec := do(h, httptest.NewRequest(x.method, "/api/setlists/"+id, nil)); rec.Code != x.want {
			t.Errorf("%s: %d %s, want %d", x.method, rec.Code, rec.Body, x.want)
		}
	}
	if rec := do(h, httptest.NewRequest("DELETE", "/api/setlists/e12", nil)); rec.Code != 400 {
		t.Errorf("from the editor: %d, want 400", rec.Code)
	}
}

func TestPrintColumnsAPI(t *testing.T) {
	srv := newEditorServer(t)
	body := `{"profile":"mixer","columns":["title","bpm"]}`
	if status, _ := call(t, srv, "buehne", "view", "PUT", "/api/print/columns", body); status != 403 {
		t.Errorf("viewer: want 403, got %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/print/columns", body); status != 200 {
		t.Fatalf("save: got %d", status)
	}
	if status, res := call(t, srv, "buehne", "view", "GET", "/api/print/columns", ""); status != 200 || len(res["mixer"].([]any)) != 2 {
		t.Errorf("viewer reads: %d %v", status, res)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/print/columns", `{"profile":"mixer","columns":["bpm"]}`); status != 400 {
		t.Errorf("without title: want 400, got %d", status)
	}
	// The app translates error messages, so text and parameters arrive apart.
	_, res := call(t, srv, "band", "pw", "PUT", "/api/print/columns", `{"profile":"mixer","columns":["title","X!"]}`)
	want := `{"details":{"message":"invalid column “{column}”","params":{"column":"X!"}},"error":"invalid column “X!”"}`
	if got, _ := json.Marshal(res); string(got) != want {
		t.Errorf("got %s", got)
	}
}

func TestStageColumnsAPI(t *testing.T) {
	srv := newEditorServer(t)
	// A device that has not loaded the new version of the app yet still sends the former name.
	body := `{"view":"metronom","columns":["title","bpm","startBy"]}`
	if status, _ := call(t, srv, "buehne", "view", "PUT", "/api/stage/columns", body); status != 403 {
		t.Errorf("viewer: want 403, got %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/stage/columns", body); status != 200 {
		t.Fatalf("save: got %d", status)
	}
	// Everyone gets them with the settings, which the devices keep for offline use.
	status, res := call(t, srv, "buehne", "view", "GET", "/api/settings", "")
	columns, _ := res["columns"].(map[string]any)
	if status != 200 || len(columns) != 1 || len(columns["metronome"].([]any)) != 3 {
		t.Errorf("viewer reads: %d %v", status, res["columns"])
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/stage/columns", `{"view":"x","columns":["title"]}`); status != 400 {
		t.Errorf("unknown view: want 400, got %d", status)
	}
	// The tables: who may edit one may choose its columns.
	for view, columns := range map[string]string{"repertoire": `["title","c1","p1"]`, "gigs": `["date","title"]`} {
		body := `{"view":"` + view + `","columns":` + columns + `}`
		if status, _ := call(t, srv, "buehne", "view", "PUT", "/api/stage/columns", body); status != 403 {
			t.Errorf("%s, viewer: want 403, got %d", view, status)
		}
		if status, res := call(t, srv, "band", "pw", "PUT", "/api/stage/columns", body); status != 200 || res[view] == nil {
			t.Errorf("%s: got %d %v", view, status, res)
		}
	}
}

func TestEditorAPIAndRoles(t *testing.T) {
	srv := newEditorServer(t)
	status, created := call(t, srv, "band", "pw", "POST", "/api/editor/setlists", `{"gig":{"date":"2026-12-21","venue":"Springfield"}}`)
	if status != 201 {
		t.Fatalf("create: %d %v", status, created)
	}
	if status, _ := call(t, srv, "buehne", "view", "POST", "/api/editor/setlists", `{"gig":{"date":"2026-12-22"}}`); status != 403 {
		t.Errorf("viewer create: want 403, got %d", status)
	}
	if status, _ := call(t, srv, "buehne", "view", "GET", "/api/editor/setlists/1", ""); status != 200 {
		t.Errorf("viewer read: want 200, got %d", status)
	}
	if status, me := call(t, srv, "buehne", "view", "GET", "/api/me", ""); status != 200 || !strings.Contains(toJSON(me), `"viewer"`) {
		t.Errorf("me: %d %v", status, me)
	}

	body := `{"version":1,"name":"Springfield","gig":{"date":"2026-12-21"},"present":[1,2,3,4],"substitutes":[],
		"sections":[{"kind":"set","name":"Set 1","entries":[{"arrangementId":3,"castId":null,"isReserve":false,"note":""}]}]}`
	if status, res := call(t, srv, "band", "pw", "PUT", "/api/editor/setlists/1", body); status != 200 || res["version"].(float64) != 2 {
		t.Fatalf("save: %d %v", status, res)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/editor/setlists/1", body); status != 409 {
		t.Errorf("stale version: want 409, got %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/editor/setlists/1", strings.Replace(body, `"set"`, `"bogus"`, 1)); status != 400 {
		t.Errorf("bad kind: want 400")
	}

	// The stage view lists the edited setlist and gets it in its row format.
	req := httptest.NewRequest("GET", srv.URL+"/api/setlists", nil)
	req.RequestURI = ""
	req.AddCookie(signIn(t, srv.Config.Handler, "buehne", "view"))
	res, _ := srv.Client().Do(req)
	var list []setlist.Summary
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list) != 1 || list[0].ID != "e1" || list[0].SongCount != 1 || list[0].Date != "2026-12-21" {
		t.Fatalf("stage list: %+v", list)
	}
	// The demo has no lyrics files and no sheets, but tempos.
	if g := list[0].Gaps; g == nil || g.Songs != 1 || len(g.BPM) != 0 ||
		strings.Join(g.Lyrics, "|") != "Black Velvet" || strings.Join(g.Sheets, "|") != "Black Velvet" {
		t.Errorf("gaps: %+v", g)
	}
	status, sl := call(t, srv, "buehne", "view", "GET", "/api/setlists/e1", "")
	if status != 200 || !strings.Contains(toJSON(sl), `"singer":"Lena"`) || !strings.Contains(toJSON(sl), `"songName":"Black Velvet"`) {
		t.Fatalf("stage setlist: %d %s", status, toJSON(sl))
	}
	if status, _ := call(t, srv, "band", "pw", "DELETE", "/api/setlists/e1", ""); status != 400 {
		t.Errorf("stage delete of editor setlist: want 400, got %d", status)
	}
	if status, _ := call(t, srv, "buehne", "view", "DELETE", "/api/editor/setlists/1", ""); status != 403 {
		t.Errorf("viewer delete: want 403")
	}
	if status, _ := call(t, srv, "band", "pw", "DELETE", "/api/editor/setlists/1", ""); status != 204 {
		t.Errorf("delete: want 204, got %d", status)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestSongsAPIAndRoles(t *testing.T) {
	srv := newEditorServer(t)
	status, song := call(t, srv, "buehne", "view", "GET", "/api/songs/3", "")
	if status != 200 || song["title"] != "Black Velvet" {
		t.Fatalf("get: %d %v", status, song)
	}
	body := `{"songTitle":"Neuer Song","artist":"Band","active":true,"gemaRelevant":true,"casts":[{"mode":"all"}]}`
	if status, _ := call(t, srv, "buehne", "view", "POST", "/api/songs", body); status != 403 {
		t.Fatalf("viewer may not create: %d", status)
	}
	status, created := call(t, srv, "band", "pw", "POST", "/api/songs", body)
	if status != 201 || created["title"] != "Neuer Song" {
		t.Fatalf("create: %d %v", status, created)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/songs/3", `{"songTitle":"x","updatedAt":"2000-01-01 00:00:00"}`); status != 409 {
		t.Fatalf("want conflict, got %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "GET", "/api/songs/999", ""); status != 404 {
		t.Fatalf("want 404, got %d", status)
	}
	req := httptest.NewRequest("GET", srv.URL+"/api/persons", nil)
	req.RequestURI = ""
	req.AddCookie(signIn(t, srv.Config.Handler, "band", "pw"))
	res, err := srv.Client().Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("persons: %v %v", err, res.StatusCode)
	}
	res.Body.Close()
}

func TestSongsBulkAPI(t *testing.T) {
	srv := newEditorServer(t)
	body := `{"ids":[1,2],"set":{"readiness":{"5":"yes"}}}`
	if status, _ := call(t, srv, "buehne", "view", "POST", "/api/songs/bulk", body); status != 403 {
		t.Fatalf("viewer: %d", status)
	}
	if status, out := call(t, srv, "band", "pw", "POST", "/api/songs/bulk", body); status != 200 || out["updated"] != float64(2) {
		t.Fatalf("bulk: %d %v", status, out)
	}
	if status, out := call(t, srv, "band", "pw", "POST", "/api/songs/bulk-delete", `{"ids":[2]}`); status != 200 || len(out["deleted"].([]any)) != 1 {
		t.Fatalf("bulk delete: %d %v", status, out)
	}
}

func TestSongsUndoAPI(t *testing.T) {
	srv := newEditorServer(t)
	req := httptest.NewRequest("POST", srv.URL+"/api/songs/bulk", strings.NewReader(`{"ids":[1,2],"set":{"startBy":"Tim"}}`))
	req.RequestURI = ""
	req.AddCookie(signIn(t, srv.Config.Handler, "band", "pw"))
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	body := `{"step":` + res.Header.Get("Undo-Step") + `}`
	if status, _ := call(t, srv, "buehne", "view", "POST", "/api/songs/undo", body); status != 403 {
		t.Fatalf("viewer: %d", status)
	}
	status, out := call(t, srv, "band", "pw", "POST", "/api/songs/undo", body)
	if status != 200 || len(out["songs"].([]any)) != 2 || out["step"] == float64(0) {
		t.Fatalf("undo: %d %v", status, out)
	}
	if _, song := call(t, srv, "band", "pw", "GET", "/api/songs/1", ""); song["startBy"] == "Tim" {
		t.Fatal("not undone")
	}
	if status, _ := call(t, srv, "band", "pw", "POST", "/api/songs/undo", body); status != 404 {
		t.Fatalf("twice: %d", status)
	}
}

func TestDefaultPadding(t *testing.T) {
	srv := newEditorServer(t)
	if status, s := call(t, srv, "buehne", "view", "GET", "/api/editor/settings", ""); status != 200 || s["paddingPct"].(float64) != 7 {
		t.Fatalf("default: %d %v", status, s)
	}
	_, a := call(t, srv, "band", "pw", "POST", "/api/editor/setlists", `{"gig":{"date":"2026-12-21"}}`)
	if a["paddingPct"].(float64) != 7 {
		t.Errorf("new setlist: want 7 %%, got %v", a["paddingPct"])
	}
	_, b := call(t, srv, "band", "pw", "POST", "/api/editor/setlists", `{"paddingPct":0,"gig":{"date":"2026-12-22"}}`)
	if b["paddingPct"].(float64) != 0 {
		t.Errorf("explicit 0 must stay 0, got %v", b["paddingPct"])
	}
	if status, _ := call(t, srv, "buehne", "view", "PUT", "/api/editor/settings", `{"paddingPct":5}`); status != 403 {
		t.Errorf("viewer may not change settings, got %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/editor/settings", `{"paddingPct":150}`); status != 400 {
		t.Errorf("150 %%: want 400, got %d", status)
	}
	status, res := call(t, srv, "band", "pw", "PUT", "/api/editor/settings", `{"paddingPct":8}`)
	if status != 200 || res["paddingPct"].(float64) != 8 {
		t.Fatalf("set default: %d %v", status, res)
	}
	_, got := call(t, srv, "band", "pw", "GET", "/api/editor/setlists/2", "")
	if got["paddingPct"].(float64) != 0 || got["version"].(float64) != 1 {
		t.Errorf("existing setlist must keep its padding: %v %v", got["paddingPct"], got["version"])
	}
	_, c := call(t, srv, "band", "pw", "POST", "/api/editor/setlists", `{"gig":{"date":"2026-12-23"}}`)
	if c["paddingPct"].(float64) != 8 {
		t.Errorf("new default: want 8, got %v", c["paddingPct"])
	}
}
