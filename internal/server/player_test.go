package server

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
)

// playerHandler has two bands with one recording each: Black Velvet (100).
func playerHandler(t *testing.T) http.Handler {
	t.Helper()
	var bands []Band
	for _, id := range []string{"first-band", "second-band"} {
		b := testBand(t, id, map[string]string{"first-band": "First Band", "second-band": "Second Band"}[id])
		if _, err := b.Editor.DB().Exec(`INSERT OR IGNORE INTO recording(arrangement_id, media_file_id, kind) VALUES (3, 100, 'original')`); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO media_file(id, kind, status, storage, source_path) VALUES (101, 'audio', 'linked', 'nextcloud', 'Black Velvet (Alt).mp3')`,
			`INSERT INTO recording(arrangement_id, media_file_id, kind, label) VALUES (3, 101, 'voice', 'Alt')`,
		} {
			if _, err := b.Editor.DB().Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		bands = append(bands, b)
	}
	h, err := New(Config{Bands: bands, UI: fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true, ExercisesDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// playerApp sends requests as Tempus does: token and salt in the address, no cookie.
type playerApp struct {
	t    *testing.T
	h    http.Handler
	auth url.Values
}

func newPlayerApp(t *testing.T, h http.Handler, login, password string) playerApp {
	t.Helper()
	rec := send(h, signIn(t, h, login, password), "POST", "/api/session/player", "")
	var out struct{ Password string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || out.Password == "" {
		t.Fatalf("password for player apps: %d %s", rec.Code, rec.Body)
	}
	sum := md5.Sum([]byte(out.Password + "salt"))
	return playerApp{t, h, url.Values{"u": {login}, "t": {hex.EncodeToString(sum[:])}, "s": {"salt"}, "v": {"1.15.0"}, "c": {"Tempus"}, "f": {"json"}}}
}

func (a playerApp) raw(method string, header http.Header, params ...string) *httptest.ResponseRecorder {
	q := url.Values{}
	for k, v := range a.auth {
		q[k] = v
	}
	for i := 0; i < len(params); i += 2 {
		q.Set(params[i], params[i+1])
	}
	req := httptest.NewRequest("GET", "/rest/"+method+"?"+q.Encode(), nil)
	for k, v := range header {
		req.Header[k] = v
	}
	return do(a.h, req)
}

type playerAnswer struct {
	Status string
	Error  struct{ Code int }

	Playlists struct{ Playlist []playerPlaylist }
	Playlist  playerPlaylist
	Song      playerSong
	Album     playerAlbum
	Artist    playerArtist
	Artists   struct {
		Index []struct{ Artist []playerArtist }
	}
	AlbumList2    struct{ Album []playerAlbum }
	SearchResult3 struct{ Song []playerSong }
	Directory     struct{ Child []playerSong }
	Lyrics        struct{ Value string }
}

func (a playerApp) get(method string, params ...string) playerAnswer {
	a.t.Helper()
	rec := a.raw(method, nil, params...)
	var out struct {
		R playerAnswer `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 || out.R.Status == "" {
		a.t.Fatalf("%s: %d %s", method, rec.Code, rec.Body)
	}
	return out.R
}

func TestPlayerApp(t *testing.T) {
	h := playerHandler(t)
	admin := signIn(t, h, "band", "pw")
	id := createSetlist(t, h, admin, "Silvester", 3, "")
	createSetlist(t, h, admin, "Ohne MP3", 1, "")
	app := newPlayerApp(t, h, "buehne", "view")

	if r := app.get("ping"); r.Status != "ok" {
		t.Fatalf("ping: %+v", r)
	}
	list := app.get("getPlaylists.view").Playlists.Playlist
	want := fmt.Sprintf("first-band.e%d", id)
	// The default recordings, and the second voices on their own; not the originals, they are the default ones.
	if len(list) != 2 || list[1].ID != want+".voice" || list[1].Name != "First Band - 99-12-31 - Silvester – Second voice" || list[0].ID != want || list[0].Name != "First Band - 99-12-31 - Silvester" || list[0].SongCount != 1 {
		t.Fatalf("playlists: %+v", list)
	}
	songs := app.get("getPlaylist", "id", want).Playlist.Songs
	if len(songs) != 1 || songs[0].ID != "first-band.100" || songs[0].Title != "Black Velvet" || songs[0].Artist != "Alannah Myles" ||
		songs[0].ContentType != "audio/mpeg" || songs[0].Suffix != "mp3" || songs[0].Size != int64(len("first-band")) {
		t.Fatalf("playlist: %+v", songs)
	}
	if s := app.get("getPlaylist", "id", want+".voice").Playlist.Songs; len(s) != 1 || s[0].ID != "first-band.101" || s[0].Title != "Black Velvet (Alt)" {
		t.Errorf("second voices: %+v", s)
	}
	if r := app.get("getPlaylist", "id", want+".nonsense"); r.Error.Code != subsonicNotFound {
		t.Errorf("unknown kind: %+v", r)
	}
	for _, method := range []string{"stream", "download"} {
		if rec := app.raw(method, nil, "id", songs[0].ID); rec.Code != 200 || rec.Body.String() != "first-band" || rec.Header().Get("Content-Type") != "audio/mpeg" {
			t.Errorf("%s: %d %s", method, rec.Code, rec.Body)
		}
	}
	if rec := app.raw("stream", http.Header{"Range": {"bytes=6-"}}, "id", songs[0].ID, "maxBitRate", "0"); rec.Code != 206 || rec.Body.String() != "band" {
		t.Errorf("seeking: %d %s", rec.Code, rec.Body)
	}

	// The library: band, kind of recording, recordings.
	artists := app.get("getArtists").Artists.Index
	if len(artists) != 1 || artists[0].Artist[0].ID != "first-band" {
		t.Errorf("artists: %+v", artists)
	}
	if a := app.get("getArtist", "id", "first-band").Artist; a.Name != "First Band" || len(a.Albums) != 2 || a.Albums[0].ID != "first-band.original" {
		t.Errorf("artist: %+v", a)
	}
	if a := app.get("getAlbum", "id", "first-band.original").Album; len(a.Songs) != 1 || a.Songs[0].ID != "first-band.100" {
		t.Errorf("album: %+v", a)
	}
	if a := app.get("getAlbumList2", "type", "alphabeticalByName").AlbumList2.Album; len(a) != 2 || a[0].Name != "Original" {
		t.Errorf("albums: %+v", a)
	}
	if d := app.get("getMusicDirectory", "id", "first-band").Directory.Child; len(d) != 2 || !d[0].IsDir {
		t.Errorf("folder of the band: %+v", d)
	}
	if s := app.get("getSong", "id", "first-band.100").Song; s.Title != "Black Velvet" {
		t.Errorf("song: %+v", s)
	}
	for query, n := range map[string]int{"velvet alannah": 2, "velvet alt": 1, `""`: 2, "nothing": 0} {
		if s := app.get("search3", "query", query).SearchResult3.Song; len(s) != n {
			t.Errorf("search %s: %+v", query, s)
		}
	}

	// Nothing of the other band, nothing to change, no errors for what the app asks on its own.
	for method, param := range map[string]string{"getPlaylist": "second-band.e1", "getAlbum": "second-band.original", "getSong": "second-band.100", "stream": "second-band.100", "getArtist": "second-band"} {
		if r := app.get(method, "id", param); r.Status != "failed" || r.Error.Code != subsonicNotFound {
			t.Errorf("other band, %s: %+v", method, r)
		}
	}
	for _, x := range []string{"", "x", "first-band", "first-band.", "first-band.e99", "first-band.x/../100", "..", "first-band.100/../../users"} {
		if r := app.get("stream", "id", x); r.Status != "failed" {
			t.Errorf("stream %q: %+v", x, r)
		}
	}
	if r := app.get("deletePlaylist", "id", want); r.Error.Code != subsonicDenied {
		t.Errorf("delete: %+v", r)
	}
	for _, method := range []string{"scrobble", "getStarred2", "getGenres", "getRandomSongs", "getIndexes", "getMusicFolders", "getLicense"} {
		if r := app.get(method); r.Status != "ok" {
			t.Errorf("%s: %+v", method, r)
		}
	}
}

// The playlist has the recording at the pitch of the singers, as Practice does.
func TestPlayerAppPitch(t *testing.T) {
	b := testBand(t, "first-band", "First Band")
	for _, q := range []string{
		`INSERT OR IGNORE INTO recording(arrangement_id, media_file_id, kind) VALUES (3, 100, 'original')`,
		`INSERT INTO media_file(id, kind, status, storage, source_path) VALUES (101, 'audio', 'linked', 'nextcloud', 'Black Velvet -1HT.mp3')`,
		`INSERT INTO recording(arrangement_id, media_file_id, kind, label) VALUES (3, 101, 'transposed', '-1HT')`,
		`UPDATE arrangement_cast SET singer_mode = 'all', pitch_shift = '-1HT' WHERE arrangement_id = 3`,
	} {
		if _, err := b.Editor.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	h, err := New(Config{Bands: []Band{b}, UI: fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	id := createSetlist(t, h, signIn(t, h, "band", "pw"), "Silvester", 3, "")
	songs := newPlayerApp(t, h, "buehne", "view").get("getPlaylist", "id", fmt.Sprintf("first-band.e%d", id)).Playlist.Songs
	if len(songs) != 1 || songs[0].ID != "first-band.101" {
		t.Errorf("playlist: %+v", songs)
	}
}

func TestPlayerAppAccess(t *testing.T) {
	h := playerHandler(t)
	admin := signIn(t, h, "band", "pw")
	own := createSetlist(t, h, admin, "Mit Tim", 3, `{"personId":7,"role":"drums"}`)
	other := createSetlist(t, h, admin, "Ohne Tim", 3, "")

	// The password of the account and the cookie of the browser do not open the API for player apps.
	for name, query := range map[string]string{"account password": "u=band&p=pw", "empty": "u=band&p=", "nobody": ""} {
		if body := send(h, admin, "GET", "/rest/getPlaylists?f=json&"+query, "").Body.String(); !strings.Contains(body, `"failed"`) || strings.Contains(body, "Tim") {
			t.Errorf("%s: %s", name, body)
		}
	}

	// Administrators hear all bands, with the band in the name.
	all := newPlayerApp(t, h, "band", "pw")
	// The second voices only follow the latest gig and those to come.
	if l := all.get("getPlaylists").Playlists.Playlist; len(l) < 3 || l[0].Name != "First Band - 99-12-31 - Ohne Tim" {
		t.Errorf("admin: %+v", l)
	}
	if rec := all.raw("stream", nil, "id", "second-band.100"); rec.Body.String() != "second-band" {
		t.Errorf("second band: %s", rec.Body)
	}

	// Substitutes only see their own setlists.
	send(h, admin, "POST", "/api/users", `{"login":"tim","active":true,"bands":["first-band"],"personId":7,"password":"lang genug!"}`)
	tim := newPlayerApp(t, h, "tim", "lang genug!")
	if l := tim.get("getPlaylists").Playlists.Playlist; len(l) != 2 || l[0].Name != "First Band - 99-12-31 - Mit Tim" {
		t.Errorf("substitute: %+v", l)
	}
	if r := tim.get("getPlaylist", "id", fmt.Sprintf("first-band.e%d", own)); len(r.Playlist.Songs) != 1 {
		t.Errorf("own setlist: %+v", r)
	}
	if r := tim.get("getPlaylist", "id", fmt.Sprintf("first-band.e%d", other)); r.Error.Code != subsonicNotFound {
		t.Errorf("other setlist: %+v", r)
	}
	if rec := tim.raw("stream", nil, "id", "first-band.100"); rec.Body.String() != "first-band" {
		t.Errorf("recording: %s", rec.Body)
	}

	// Lyrics by title, also of another recording; substitutes only those of their own setlists.
	for _, title := range []string{"Black Velvet, Alannah Myles", "Angels, Robbie Williams"} {
		rec := send(h, admin, "POST", "/api/texts", fmt.Sprintf(`{"title":%q,"html":"<p>la</p><p>li</p>","mode":"voices"}`, title))
		if rec.Code != 201 {
			t.Fatalf("lyrics: %d %s", rec.Code, rec.Body)
		}
	}
	for _, x := range []struct {
		app           playerApp
		title, artist string
		want          string
	}{
		{all, "Black Velvet", "Alannah Myles", "la\nli"},
		{all, "Black Velvet (Alt)", "Alannah Myles", "la\nli"},
		{all, "Black Velvet", "Somebody Else", ""},
		{all, "Angels", "Robbie Williams", "la\nli"},
		{tim, "Black Velvet", "Alannah Myles", "la\nli"},
		{tim, "Angels", "Robbie Williams", ""},
	} {
		if r := x.app.get("getLyrics", "title", x.title, "artist", x.artist); r.Status != "ok" || r.Lyrics.Value != x.want {
			t.Errorf("lyrics of %s for %s: %+v", x.title, x.app.auth.Get("u"), r.Lyrics)
		}
	}

	// The password opens nothing else, and is gone once removed.
	if rec := do(h, httptest.NewRequest("GET", "/api/setlists?"+tim.auth.Encode(), nil)); rec.Code != 401 {
		t.Errorf("app API: %d", rec.Code)
	}
	timCookie := signIn(t, h, "tim", "lang genug!")
	if rec := send(h, timCookie, "DELETE", "/api/session/player", ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if r := tim.get("ping"); r.Error.Code != subsonicLogin {
		t.Errorf("after removing: %+v", r)
	}
	if body := send(h, timCookie, "GET", "/api/session/player", "").Body.String(); !strings.Contains(body, `"created":0`) {
		t.Errorf("status: %s", body)
	}
}
