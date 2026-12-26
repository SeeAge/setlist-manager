package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

func TestRecordings(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := db.Open(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	db.LoadDemo(ctx, d)
	// A database from before there were several recordings: one MP3 per song.
	d.Exec(`INSERT INTO media_file(id, kind, legacy_ref) VALUES (100, 'audio', 'Black Velvet - Alannah Myles -1HT')`)
	d.Exec(`UPDATE arrangement SET audio_file_id = 100 WHERE id = 3`)
	d.Exec(`DROP TABLE recording`)
	d.Close()
	if d, err = db.Open(ctx, file); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "Karaoke"), 0o755)
	for _, f := range []string{"Black Velvet - Alannah Myles -1HT.mp3", "Black Velvet - Alannah Myles.mp3", "Karaoke/Black Velvet (Karaoke).mp3", "Something else.mp3"} {
		os.WriteFile(filepath.Join(root, f), []byte(f), 0o644)
	}
	lib := media.New(d, root, "")
	lib.Scan(ctx)
	store, _ := setlist.NewStore(t.TempDir())
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: editor.NewStore(d), Lyrics: NewLyrics(t.TempDir(), nil), Media: lib}},
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	req := func(user, pw, method, path, body string, out any) (status int, step string) {
		t.Helper()
		r := httptest.NewRequest(method, srv.URL+path, strings.NewReader(body))
		r.RequestURI = ""
		r.AddCookie(signIn(t, srv.Config.Handler, user, pw))
		res, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatalf("%s %s: %s", method, path, data)
			}
		}
		return res.StatusCode, res.Header.Get("Undo-Step")
	}
	// kind:label:default of the recordings of Black Velvet
	state := func() string {
		t.Helper()
		var list []editor.RecordingSong
		req("buehne", "view", "GET", "/api/recordings", "", &list)
		var out []string
		for _, s := range list {
			if s.ID != 3 {
				continue
			}
			for _, r := range s.Recordings {
				x := r.Kind + ":" + r.Label
				if r.Default {
					x += "*"
				}
				if !r.Linked {
					x += "?"
				}
				out = append(out, x)
			}
		}
		return strings.Join(out, " ")
	}
	if s := state(); s != "transposed:-1HT*" {
		t.Fatalf("taken over: %s", s)
	}

	var free []editor.UnassignedFile
	req("buehne", "view", "GET", "/api/recordings/unassigned", "", &free)
	if js, _ := json.Marshal(free); string(js) != `[{"path":"Black Velvet - Alannah Myles.mp3","kind":"original","songs":[3]},{"path":"Something else.mp3","kind":"original","songs":[]},{"path":"Karaoke/Black Velvet (Karaoke).mp3","kind":"karaoke","songs":[3]}]` {
		t.Fatalf("unassigned: %s", js)
	}

	// A song that is no longer in the repertoire is suggested, too, unless one that still is fits.
	d.Exec(`UPDATE arrangement SET is_active = 0 WHERE id = 3`)
	var former []editor.UnassignedFile
	req("buehne", "view", "GET", "/api/recordings/unassigned", "", &former)
	if len(former) != 3 || !slices.Equal(former[0].Songs, []int64{3}) {
		t.Fatalf("no longer in the repertoire: %+v", former)
	}
	d.Exec(`INSERT INTO arrangement(id, song_id, stage_title) SELECT 9000, song_id, stage_title || ' ' FROM arrangement WHERE id = 3`)
	req("buehne", "view", "GET", "/api/recordings/unassigned", "", &former)
	if !slices.Equal(former[0].Songs, []int64{9000}) {
		t.Fatalf("in the repertoire first: %+v", former)
	}
	d.Exec(`DELETE FROM arrangement WHERE id = 9000`)
	d.Exec(`UPDATE arrangement SET is_active = 1 WHERE id = 3`)

	add := `[{"arrangementId":3,"path":"Black Velvet - Alannah Myles.mp3","kind":"original"},{"arrangementId":3,"path":"Karaoke/Black Velvet (Karaoke).mp3","kind":"karaoke","label":" with choir "}]`
	if status, _ := req("buehne", "view", "POST", "/api/recordings", add, nil); status != 403 {
		t.Fatalf("viewer adds: %d", status)
	}
	if status, _ := req("band", "pw", "POST", "/api/recordings", `[{"arrangementId":3,"path":"../secret.mp3","kind":"original"}]`, nil); status != 400 {
		t.Fatalf("file outside the folder: %d", status)
	}
	if status, step := req("band", "pw", "POST", "/api/recordings", add, nil); status != 201 || step == "" {
		t.Fatalf("add: %d %q", status, step)
	}
	all := "original: transposed:-1HT* karaoke:with choir"
	if s := state(); s != all {
		t.Fatalf("added: %s", s)
	}
	var orig int64
	d.QueryRow(`SELECT media_file_id FROM recording WHERE arrangement_id = 3 AND kind = 'original'`).Scan(&orig)

	// Without the default one, the next takes over; undo brings both back.
	status, step := req("band", "pw", "DELETE", "/api/recordings/3/100", "", nil)
	if s := state(); status != 204 || s != "original:* karaoke:with choir" {
		t.Fatalf("removed: %d %s", status, s)
	}
	if status, _ := req("band", "pw", "POST", "/api/songs/undo", `{"step":`+step+`}`, nil); status != 200 || state() != all {
		t.Fatalf("undo: %d %s", status, state())
	}

	// All of them reach Practice. "audio" is not the default one but the original, because Lena sings it unshifted.
	req("band", "pw", "POST", "/api/editor/setlists", `{"name":"Test","gig":{"date":"2026-12-21"},"sections":[{"kind":"set","name":"Set 1","entries":[{"arrangementId":3}]}]}`, nil)
	var sl setlist.Setlist
	req("buehne", "view", "GET", "/api/setlists/e1", "", &sl)
	e := sl.Entries[1]
	if len(e.Recordings) != 3 || e.Recordings[0].URL != e.Audio.URL || e.Recordings[2].Label != "with choir" || e.Recordings[0].Name != "Black Velvet - Alannah Myles" {
		t.Fatalf("setlist: %+v", e)
	}

	// Another default; saving the song in the repertoire keeps the recordings, deleting and undoing too.
	if status, _ := req("band", "pw", "PUT", "/api/recordings/3/"+jsonInt(orig), `{"kind":"original","label":"","default":true}`, nil); status != 200 {
		t.Fatalf("default: %d", status)
	}
	all = "original:* transposed:-1HT karaoke:with choir"
	var song editor.SongDetail
	req("band", "pw", "GET", "/api/songs/3", "", &song)
	if song.Original == nil || song.Original.MediaID != orig {
		t.Fatalf("original in the repertoire: %+v", song.Original)
	}
	body, _ := json.Marshal(song)
	if status, _ := req("band", "pw", "PUT", "/api/songs/3", string(body), nil); status != 200 || state() != all {
		t.Fatalf("saved in the repertoire: %d %s", status, state())
	}
	d.Exec(`DELETE FROM setlist`)
	if status, step = req("band", "pw", "DELETE", "/api/songs/3", "", nil); status != 204 || state() != "" {
		t.Fatalf("delete song: %d", status)
	}
	if status, _ := req("band", "pw", "POST", "/api/songs/undo", `{"step":`+step+`}`, nil); status != 200 || state() != all {
		t.Fatalf("undo delete: %d %s", status, state())
	}
	// A file that is gone is marked, not dropped.
	os.Remove(filepath.Join(root, "Black Velvet - Alannah Myles -1HT.mp3"))
	lib.Scan(ctx)
	if s := state(); !strings.Contains(s, "transposed:-1HT?") {
		// The scan falls back to a file of the same name only, so nothing else may take its place.
		t.Fatalf("missing file: %s", s)
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }
