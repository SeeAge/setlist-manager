package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"net/url"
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

func TestTags(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	db.LoadDemo(ctx, d)
	own := t.TempDir()
	const old = "Black Velvet - Alannah Myles.mp3"
	os.WriteFile(filepath.Join(own, old), []byte("\xff\xfbold"), 0o644)
	os.WriteFile(filepath.Join(own, "Track01.mp3"), []byte("\xff\xfbtrack"), 0o644)
	os.WriteFile(filepath.Join(own, "Wrong - Type.mp3"), []byte("RIFF    WAVE"), 0o644)
	lib, songs := media.New(d, "", own), editor.NewStore(d)
	TagUploads(lib, songs)
	store, _ := setlist.NewStore(t.TempDir())
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Editor: songs, Lyrics: NewLyrics(t.TempDir(), nil), Media: lib}},
		UI:       fstest.MapFS{"index.html": {Data: []byte("x")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	do := func(user, pw, method, path, body string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(signIn(t, h, user, pw))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		data, _ := io.ReadAll(w.Body)
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatalf("%s %s: %s", method, path, data)
			}
		}
		return w.Code
	}
	tags := func(file string) string {
		t.Helper()
		var x fileTags
		if code := do("band", "pw", "GET", "/api/media/tags?path="+url.QueryEscape(file), "", &x); code != 200 {
			t.Fatalf("%s: %d", file, code)
		}
		return x.Title + "|" + x.Artist
	}

	if code := do("buehne", "view", "GET", "/api/media/tags", "", nil); code != 403 {
		t.Fatalf("viewer: %d", code)
	}
	var list []fileTags
	do("band", "pw", "GET", "/api/media/tags", "", &list)
	if len(list) != 3 || list[0].Suggested == nil || list[0].Suggested.Title != "Black Velvet" || list[1].Suggested != nil || list[2].Error == nil {
		t.Fatalf("list: %+v", list)
	}

	// Set several; one that was changed since and one that is no MP3 are reported.
	var res struct{ Failed []struct{ Path string } }
	body := `[{"path":"app:/` + old + `","version":"` + list[0].Version + `","title":"Black Velvet","artist":"Alannah Myles"},
		{"path":"app:/Track01.mp3","version":"1-1","title":"a","artist":"b"},{"path":"app:/Wrong - Type.mp3","version":"","title":"a","artist":"b"},{"path":"app:/../x.mp3","title":"a"}]`
	if code := do("band", "pw", "POST", "/api/media/tags", body, &res); code != 200 || len(res.Failed) != 3 {
		t.Fatalf("set: %d %+v", code, res)
	}
	if got := tags("app:/" + old); got != "Black Velvet|Alannah Myles" {
		t.Fatalf("set: %s", got)
	}

	// Uploads get theirs from the name. The same recording with other tags is not stored twice.
	var up struct {
		Path     string
		TagError any
	}
	upload := func(name, content string) string {
		do("band", "pw", "POST", "/api/media/files?name="+url.QueryEscape(name), content, &up)
		return up.Path
	}
	if got := upload(old, "\xff\xfbold"); got != "app:/"+old {
		t.Fatalf("the same again: %s", got)
	}
	file := upload("Black Velvet - Alannah Myles -1HT.mp3", "\xff\xfbnew")
	if got := tags(file); got != "Black Velvet -1HT|Alannah Myles" {
		t.Fatalf("uploaded: %s", got)
	}
	if got := upload("Riff - Raff.mp3", "RIFF    WAVEx"); got != "app:/Riff - Raff.mp3" {
		t.Fatalf("no real MP3: %s", got)
	}

	// Renamed, the tags follow; those set by hand stay.
	rename := func(path, name, tags string) string {
		t.Helper()
		if code := do("band", "pw", "PUT", "/api/media/files", `{"path":"`+path+`","name":"`+name+`"`+tags+`}`, &up); code != 200 || up.TagError != nil {
			t.Fatalf("rename: %d %+v", code, up)
		}
		return up.Path
	}
	file = rename(file, "Black Velvet - Alannah Myles -2HT", "")
	if got := tags(file); got != "Black Velvet -2HT|Alannah Myles" {
		t.Fatalf("renamed: %s", got)
	}
	file = rename(file, "Black Velvet - Alannah Myles -2HT", `,"tags":{"title":" Mine ","artist":""}`)
	file = rename(file, "Black Velvet - Alannah Myles -3HT", "")
	if got := tags(file); got != "Mine|" {
		t.Fatalf("by hand: %s", got)
	}
	if left, _ := filepath.Glob(filepath.Join(own, ".*")); len(left) > 0 {
		t.Fatalf("left over: %v", left)
	}
}
