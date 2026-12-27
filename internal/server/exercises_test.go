package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/accounts"
)

type exerciseList struct {
	Name      string
	Exercises []accounts.Exercise
}

func exercisesOf(t *testing.T, h http.Handler, c *http.Cookie) (out exerciseList) {
	t.Helper()
	rec := send(h, c, "GET", "/api/exercises", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
		t.Fatalf("exercises: %d %s", rec.Code, rec.Body)
	}
	return out
}

func addExercise(t *testing.T, h http.Handler, c *http.Cookie, name, content string) int64 {
	t.Helper()
	rec := send(h, c, "POST", "/api/exercises?list=Einsingen&name="+name, content)
	var e accounts.Exercise
	if json.Unmarshal(rec.Body.Bytes(), &e); rec.Code != 201 || e.ID == 0 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	return e.ID
}

func titles(l exerciseList) string {
	var s []string
	for _, e := range l.Exercises {
		s = append(s, e.Title)
	}
	return strings.Join(s, ",")
}

func TestExercises(t *testing.T) {
	h := loginHandler(t)
	c := signIn(t, h, "buehne", "view") // everybody can have exercises, also without any right to edit
	if rec := send(h, c, "GET", "/api/bands?own=1", ""); strings.Contains(rec.Body.String(), ownID) {
		t.Errorf("no exercises yet: %s", rec.Body)
	}
	a, b := addExercise(t, h, c, "Lip%20trill.MP3", "aaaa"), addExercise(t, h, c, "Scales.wav", "bb")
	l := exercisesOf(t, h, c)
	if l.Name != "Einsingen" || titles(l) != "Lip trill,Scales" || l.Exercises[0].Size != 4 {
		t.Fatalf("list: %+v", l)
	}

	for _, change := range []struct{ method, path, body string }{
		{"PUT", "/api/exercises", fmt.Sprintf(`{"ids":[%d,%d]}`, b, a)},
		{"PUT", "/api/exercises", `{"name":" Vor dem  Gig "}`},
		{"PUT", fmt.Sprintf("/api/exercises/%d", a), `{"title":"Humming"}`},
	} {
		if rec := send(h, c, change.method, change.path, change.body); rec.Code != 204 {
			t.Errorf("%v: %d %s", change, rec.Code, rec.Body)
		}
	}
	if l = exercisesOf(t, h, c); l.Name != "Vor dem Gig" || titles(l) != "Scales,Humming" {
		t.Errorf("changed: %+v", l)
	}
	addExercise(t, h, c, "Last.mp3", "c")
	if l = exercisesOf(t, h, c); l.Name != "Vor dem Gig" || titles(l) != "Scales,Humming,Last" {
		t.Errorf("a new one goes to the end and keeps the name of the list: %+v", l)
	}

	// As the Android app reads it: a band with one setlist.
	if rec := send(h, c, "GET", "/api/bands", ""); strings.Contains(rec.Body.String(), ownID) {
		t.Errorf("the web app must not take the exercises for a band: %s", rec.Body)
	}
	if rec := send(h, c, "GET", "/api/bands?own=1", ""); !strings.HasSuffix(strings.TrimSpace(rec.Body.String()), `{"id":"~own","name":"Vor dem Gig","base":"/bands/~own"}]`) {
		t.Errorf("bands: %s", rec.Body)
	}
	if rec := send(h, c, "GET", ownBase+"/api/setlists", ""); !strings.Contains(rec.Body.String(), `"id":"exercises","name":"Vor dem Gig"`) {
		t.Errorf("setlists: %s", rec.Body)
	}
	file := fmt.Sprintf(ownBase+"/api/media/%d", a)
	if rec := send(h, c, "GET", ownBase+"/api/setlists/exercises", ""); !strings.Contains(rec.Body.String(), `"songName":"Humming"`) || !strings.Contains(rec.Body.String(), `"url":"`+file+`"`) {
		t.Errorf("setlist: %s", rec.Body)
	}
	if rec := send(h, c, "GET", file, ""); rec.Code != 200 || rec.Body.String() != "aaaa" || rec.Header().Get("Content-Type") != "audio/mpeg" {
		t.Errorf("file: %d %s", rec.Code, rec.Body)
	}

	for name, body := range map[string]string{"text.txt": "x", "empty.mp3": "", ".mp3": "x"} {
		if rec := send(h, c, "POST", "/api/exercises?name="+name, body); rec.Code != 400 {
			t.Errorf("upload of %s: %d", name, rec.Code)
		}
	}
	if rec := send(h, c, "DELETE", fmt.Sprintf("/api/exercises/%d", a), ""); rec.Code != 204 {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, c, "GET", file, ""); rec.Code != 404 {
		t.Errorf("deleted file: %d", rec.Code)
	}
	if l = exercisesOf(t, h, c); titles(l) != "Scales,Last" {
		t.Errorf("after deleting and refused uploads: %+v", l)
	}
}

func TestExercisesArePrivate(t *testing.T) {
	h := loginHandler(t)
	owner, admin := signIn(t, h, "buehne", "view"), signIn(t, h, "band", "pw")
	id := addExercise(t, h, owner, "Secret.mp3", "aaaa")
	one := fmt.Sprintf("/api/exercises/%d", id)
	file := fmt.Sprintf(ownBase+"/api/media/%d", id)

	if l := exercisesOf(t, h, admin); len(l.Exercises) != 0 {
		t.Errorf("an administrator sees exercises of others: %+v", l)
	}
	for _, r := range [][3]string{{"GET", file, ""}, {"PUT", one, `{"title":"x"}`}, {"DELETE", one, ""}, {"PUT", "/api/exercises", fmt.Sprintf(`{"ids":[%d]}`, id)}} {
		if rec := send(h, admin, r[0], r[1], r[2]); rec.Code != 404 {
			t.Errorf("administrator, %v: %d", r, rec.Code)
		}
		if rec := send(h, nil, r[0], r[1], r[2]); rec.Code != 401 {
			t.Errorf("without login, %v: %d", r, rec.Code)
		}
	}
	for _, path := range []string{"/api/bands?own=1", ownBase + "/api/setlists", ownBase + "/api/setlists/exercises"} {
		if rec := send(h, admin, "GET", path, ""); rec.Code != 200 || strings.Contains(rec.Body.String(), "Secret") || strings.Contains(rec.Body.String(), ownID) {
			t.Errorf("administrator, %s: %d %s", path, rec.Code, rec.Body)
		}
	}

	// Player apps: only the own ones, too.
	song := fmt.Sprintf("~own.%d", id)
	mine, other := newPlayerApp(t, h, "buehne", "view"), newPlayerApp(t, h, "band", "pw")
	if l := mine.get("getPlaylists").Playlists.Playlist; len(l) == 0 || l[0].ID != "~own.exercises" || l[0].Name != "Einsingen" || l[0].SongCount != 1 {
		t.Errorf("playlists: %+v", l)
	}
	if s := mine.get("getPlaylist", "id", "~own.exercises").Playlist.Songs; len(s) != 1 || s[0].ID != song || s[0].Title != "Secret" || s[0].Suffix != "mp3" {
		t.Errorf("playlist: %+v", s)
	}
	if s := mine.get("getSong", "id", song).Song; s.Title != "Secret" {
		t.Errorf("song: %+v", s)
	}
	if rec := mine.raw("stream", http.Header{"Range": {"bytes=2-"}}, "id", song); rec.Code != 206 || rec.Body.String() != "aa" {
		t.Errorf("stream: %d %s", rec.Code, rec.Body)
	}
	for _, p := range other.get("getPlaylists").Playlists.Playlist {
		if strings.HasPrefix(p.ID, ownID) {
			t.Errorf("playlist of somebody else: %+v", p)
		}
	}
	for method, param := range map[string]string{"getPlaylist": "~own.exercises", "getSong": song, "stream": song} {
		if r := other.get(method, "id", param); r.Error.Code != subsonicNotFound {
			t.Errorf("%s of somebody else: %+v", method, r)
		}
	}
}

func TestDeletedUserLeavesNoExercises(t *testing.T) {
	dir := t.TempDir()
	store := testAccounts(t)
	h, err := New(Config{Bands: []Band{testBand(t, "first-band", "First Band")}, UI: fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}}, Accounts: store, RequireLogin: true, ExercisesDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	c := signIn(t, h, "buehne", "view")
	addExercise(t, h, c, "Scales.mp3", "aaaa")
	files := func() int { f, _ := os.ReadDir(filepath.Clean(dir)); return len(f) }
	if files() != 1 {
		t.Fatalf("%d files", files())
	}
	users, err := store.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.Login == "buehne" {
			if rec := send(h, signIn(t, h, "band", "pw"), "DELETE", fmt.Sprintf("/api/users/%d", u.ID), ""); rec.Code != 204 {
				t.Fatalf("delete user: %d %s", rec.Code, rec.Body)
			}
		}
	}
	if files() != 0 {
		t.Errorf("%d files left", files())
	}
}
