package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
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

func TestUploads(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	db.LoadDemo(ctx, d)
	root, own := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(root, "Black Velvet.mp3"), []byte("folder"), 0o644)
	lib := media.New(d, root, own)
	store, _ := setlist.NewStore(t.TempDir())
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: editor.NewStore(d), Lyrics: NewLyrics(t.TempDir(), nil), Media: lib}},
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	req := func(user, pw, method, path, body string) (int, string, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(signIn(t, h, user, pw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		data, _ := io.ReadAll(w.Body)
		return w.Code, string(data), w.Header().Get("Undo-Step")
	}
	ok := func(method, path, body string, want int) (string, string) {
		t.Helper()
		status, data, step := req("band", "pw", method, path, body)
		if status != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, status, data, want)
		}
		return data, step
	}
	// path:default of the recordings of Black Velvet
	state := func() string {
		t.Helper()
		data, _ := ok("GET", "/api/recordings", "", 200)
		var list []editor.RecordingSong
		json.Unmarshal([]byte(data), &list)
		var out []string
		for _, s := range list {
			for _, r := range s.Recordings {
				x := r.Path
				if r.Default {
					x += "*"
				}
				if !r.Linked {
					x += "?"
				}
				if s.ID == 3 {
					out = append(out, x)
				}
			}
		}
		return strings.Join(out, " ")
	}
	is := func(want string) {
		t.Helper()
		if s := state(); s != want {
			t.Fatalf("recordings %q, want %q", s, want)
		}
	}

	for _, r := range [][3]string{{"POST", "/api/media/files?name=a.mp3", "x"}, {"PUT", "/api/media/files", `{"path":"app:/a.mp3","name":"b"}`}, {"DELETE", "/api/media/files?path=app:/a.mp3", ""}} {
		if status, _, _ := req("buehne", "view", r[0], r[1], r[2]); status != 403 {
			t.Fatalf("viewer %s: %d", r[0], status)
		}
	}
	if _, data, _ := req("buehne", "view", "GET", "/api/media", ""); !strings.Contains(data, `"canUpload":false`) {
		t.Fatal(data)
	}
	if data, _ := ok("GET", "/api/media", "", 200); !strings.Contains(data, `"canUpload":true`) {
		t.Fatal(data)
	}

	ok("POST", "/api/media/files?name=notes.txt", "x", 400)
	if data, _ := ok("POST", "/api/media/files?name=Black%20Velvet.mp3", "uploaded", 201); !strings.Contains(data, `"app:/Black Velvet.mp3"`) {
		t.Fatal(data)
	}
	// Same name in both places: each one is a recording of its own.
	ok("POST", "/api/recordings", `[{"arrangementId":3,"path":"app:/Black Velvet.mp3","kind":"original"},{"arrangementId":3,"path":"Black Velvet.mp3","kind":"live"}]`, 201)
	is("app:/Black Velvet.mp3* Black Velvet.mp3")
	var id int64
	var storage string
	d.QueryRow(`SELECT id, storage FROM media_file WHERE source_path = 'app:/Black Velvet.mp3'`).Scan(&id, &storage)
	if storage != "local" {
		t.Fatalf("storage %q", storage)
	}
	if data, _ := ok("GET", "/api/media/"+jsonInt(id), "", 200); data != "uploaded" {
		t.Fatalf("played %q", data)
	}

	// Renaming keeps the songs; a form opened before must not bring the old name back.
	song, _ := ok("GET", "/api/songs/3", "", 200)
	d.Exec(`UPDATE arrangement SET updated_at = '2020-01-01 00:00:00' WHERE id = 3`)
	song = strings.Replace(song, jsonTime(t, song), "2020-01-01 00:00:00", 1)
	ok("PUT", "/api/media/files", `{"path":"app:/Black Velvet.mp3","name":"Velvet 2"}`, 200)
	is("app:/Velvet 2.mp3* Black Velvet.mp3")
	ok("PUT", "/api/songs/3", song, 409)
	ok("PUT", "/api/media/files", `{"path":"Black Velvet.mp3","name":"x"}`, 400)
	// The old name is free again and belongs to a new file.
	ok("POST", "/api/media/files?name=Black%20Velvet.mp3", "third", 201)
	_, step := ok("POST", "/api/recordings", `[{"arrangementId":3,"path":"app:/Black Velvet.mp3","kind":"karaoke"}]`, 201)
	is("app:/Velvet 2.mp3* Black Velvet.mp3 app:/Black Velvet.mp3")
	ok("PUT", "/api/media/files", `{"path":"app:/Velvet 2.mp3","name":"black velvet"}`, 409)

	// Deleting takes the file from the song, the next recording becomes the default.
	ok("DELETE", "/api/media/files?path=app:/Velvet%202.mp3", "", 204)
	is("Black Velvet.mp3* app:/Black Velvet.mp3")
	ok("DELETE", "/api/media/files?path=app:/Velvet%202.mp3", "", 404)
	ok("DELETE", "/api/media/files?path=Black%20Velvet.mp3", "", 400)
	if files, _ := os.ReadDir(own); len(files) != 1 {
		t.Fatalf("files %v", files)
	}
	ok("POST", "/api/songs/undo", `{"step":`+step+`}`, 200)
	is("Black Velvet.mp3*")

	// A song that got a deleted file back by undo takes the file that is renamed to that name.
	_, step = ok("POST", "/api/recordings", `[{"arrangementId":3,"path":"app:/Black Velvet.mp3","kind":"karaoke"}]`, 201)
	var media int64
	d.QueryRow(`SELECT media_file_id FROM recording WHERE arrangement_id = 3 AND kind = 'karaoke'`).Scan(&media)
	_, step = ok("DELETE", "/api/recordings/3/"+jsonInt(media), "", 204)
	ok("DELETE", "/api/media/files?path=app:/Black%20Velvet.mp3", "", 204)
	ok("POST", "/api/songs/undo", `{"step":`+step+`}`, 200)
	is("Black Velvet.mp3* app:/Black Velvet.mp3?")
	ok("POST", "/api/media/files?name=Other.mp3", "other", 201)
	ok("POST", "/api/recordings", `[{"arrangementId":2,"path":"app:/Other.mp3","kind":"original"}]`, 201)
	ok("PUT", "/api/media/files", `{"path":"app:/Other.mp3","name":"Black Velvet"}`, 200)
	is("Black Velvet.mp3* app:/Black Velvet.mp3")
}

// Two versions of a song share one file: every change of the file reaches both, changes of a song only that one.
func TestSharedFile(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	db.LoadDemo(ctx, d)
	lib := media.New(d, "", t.TempDir())
	store, _ := setlist.NewStore(t.TempDir())
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: editor.NewStore(d), Lyrics: NewLyrics(t.TempDir(), nil), Media: lib}},
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	ok := func(method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(signIn(t, h, "band", "pw"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
		}
		return w.Body.String()
	}
	var id int64 // of the file, the same for both songs
	is := func(song2, song3 string) {
		t.Helper()
		var list []editor.RecordingSong
		json.Unmarshal([]byte(ok("GET", "/api/recordings", "", 200)), &list)
		got := map[int64]string{}
		for _, s := range list {
			for _, r := range s.Recordings {
				got[s.ID] += r.Kind + ":" + r.Path
				if r.Default {
					got[s.ID] += "*"
				}
				if id == 0 {
					id = r.MediaID
				}
				if r.MediaID != id || !r.Linked {
					t.Fatalf("%d: %+v", s.ID, r)
				}
			}
		}
		if got[2] != song2 || got[3] != song3 {
			t.Fatalf("recordings %v, want %q and %q", got, song2, song3)
		}
	}
	ok("POST", "/api/media/files?name=Same.mp3", "x", 201)
	ok("POST", "/api/recordings", `[{"arrangementId":2,"path":"app:/Same.mp3","kind":"original"}]`, 201)
	ok("POST", "/api/recordings", `[{"arrangementId":3,"path":"app:/Same.mp3","kind":"live"}]`, 201) // used already
	is("original:app:/Same.mp3*", "live:app:/Same.mp3*")
	if free := ok("GET", "/api/recordings/unassigned", "", 200); strings.TrimSpace(free) != "[]" {
		t.Fatal(free)
	}
	ok("PUT", "/api/media/files", `{"path":"app:/Same.mp3","name":"New"}`, 200)
	is("original:app:/New.mp3*", "live:app:/New.mp3*")
	lib.Scan(ctx)
	is("original:app:/New.mp3*", "live:app:/New.mp3*")
	ok("DELETE", "/api/recordings/3/"+jsonInt(id), "", 204)
	is("original:app:/New.mp3*", "")
	ok("POST", "/api/recordings", `[{"arrangementId":3,"path":"app:/New.mp3","kind":"original"}]`, 201)
	ok("DELETE", "/api/media/files?path=app:/New.mp3", "", 204)
	is("", "")
}

func jsonTime(t *testing.T, song string) string {
	t.Helper()
	var x struct{ UpdatedAt string }
	if err := json.Unmarshal([]byte(song), &x); err != nil {
		t.Fatal(err)
	}
	return x.UpdatedAt
}

// Without the programs for transposing the app does not offer it.
func TestTransposeMissing(t *testing.T) {
	mux := http.NewServeMux()
	registerTranspose(mux, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/transpose", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/recordings/1/1/transpose", strings.NewReader(`{"semitones":1}`)))
	if w.Code < 400 {
		t.Fatalf("%d", w.Code)
	}
}
