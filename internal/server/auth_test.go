package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/accounts"
)

// testAccounts has the admin band/pw with both bands and the viewer buehne/view of the first band.
func testAccounts(t *testing.T) *accounts.Store {
	t.Helper()
	ctx := context.Background()
	s, err := accounts.Open(ctx, filepath.Join(t.TempDir(), "users.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.EnsureEnvUser(ctx, "admin", accounts.User{Login: "band", Admin: true, Bands: []string{"first-band", "second-band"}}, "pw"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureEnvUser(ctx, "viewer", accounts.User{Login: "buehne", Bands: []string{"first-band"}}, "view"); err != nil {
		t.Fatal(err)
	}
	return s
}

var signedInUsers = map[string]*http.Cookie{} // by test and user: checking a password is slow on purpose

func signIn(t *testing.T, h http.Handler, user, password string) *http.Cookie {
	t.Helper()
	key := t.Name() + "/" + user
	if c := signedInUsers[key]; c != nil {
		return c
	}
	rec := tryLogin(h, "", user, password)
	if rec.Code != 200 {
		t.Fatalf("login %s: %d %s", user, rec.Code, rec.Body)
	}
	signedInUsers[key] = rec.Result().Cookies()[0]
	return signedInUsers[key]
}

func tryLogin(h http.Handler, ip, user, password string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(fmt.Sprintf(`{"login":%q,"password":%q}`, user, password)))
	if ip != "" {
		req.RemoteAddr = ip + ":1234"
	}
	return do(h, req)
}

func send(h http.Handler, c *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if c != nil {
		req.AddCookie(c)
	}
	return do(h, req)
}

func loginHandler(t *testing.T) http.Handler {
	t.Helper()
	h, err := New(Config{Bands: []Band{testBand(t, "first-band", "First Band"), testBand(t, "second-band", "Second Band")},
		UI:       fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}},
		Accounts: testAccounts(t), RequireLogin: true, Version: Version{Commit: "abc123"}, AndroidApp: filepath.Join(t.TempDir(), "android", "app.apk"), ExercisesDir: filepath.Join(t.TempDir(), "exercises")})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestDataNeedsLogin(t *testing.T) {
	h := loginHandler(t)
	for _, path := range []string{"/api/bands", "/api/session", "/api/users", "/api/me", "/api/settings", "/api/setlists", "/api/media/100",
		"/api/lyrics/x", "/api/repertoire", "/bands/second-band/api/repertoire", "/bands/second-band/api/media/100"} {
		if rec := send(h, nil, "GET", path, ""); rec.Code != 401 {
			t.Errorf("GET %s without login: %d", path, rec.Code)
		}
		if rec := send(h, &http.Cookie{Name: sessionCookie, Value: "erfunden"}, "GET", path, ""); rec.Code != 401 {
			t.Errorf("GET %s with an invented session: %d", path, rec.Code)
		}
	}
	for _, c := range [][2]string{{"POST", "/api/users"}, {"DELETE", "/api/users/1"}, {"PUT", "/api/session/password"}, {"DELETE", "/api/songs/1"}} {
		if rec := send(h, nil, c[0], c[1], "{}"); rec.Code != 401 {
			t.Errorf("%s %s without login: %d", c[0], c[1], rec.Code)
		}
	}
	// App, service worker and health check work without login (the login page is part of the app).
	for _, path := range []string{"/", "/sw.js", "/health"} {
		if rec := send(h, nil, "GET", path, ""); rec.Code != 200 || rec.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("GET %s: %d", path, rec.Code)
		}
	}
}

func TestLoginRequiresAccounts(t *testing.T) {
	_, err := New(Config{Bands: []Band{testBand(t, "first-band", "First Band")}, RequireLogin: true, UI: fstest.MapFS{}})
	if err == nil {
		t.Fatal("must not start without protection")
	}
}

func TestLoginCookieAndLogout(t *testing.T) {
	h := loginHandler(t)
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"login":" Band ","password":"pw"}`))
	req.Host = "setlist.example.org"
	req.Header.Set("Origin", "https://setlist.example.org")
	rec := do(h, req)
	if rec.Code != 200 {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	c := rec.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge < 86400 {
		t.Errorf("cookie: %+v", c)
	}
	if rec := send(h, c, "GET", "/api/session", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"roles":["admin"]`) {
		t.Fatalf("session: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, c, "GET", "/api/session", ""); !strings.Contains(rec.Body.String(), `"version":{"commit":"abc123"}`) {
		t.Errorf("version: %s", rec.Body)
	}
	if rec := send(h, c, "POST", "/api/logout", ""); rec.Code != 204 || rec.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := send(h, c, "GET", "/api/session", ""); rec.Code != 401 {
		t.Fatalf("session after logout: %d", rec.Code)
	}
	if c := tryLogin(h, "", "band", "pw").Result().Cookies()[0]; c.Secure {
		t.Error("over http (home network) the cookie must not be Secure")
	}
}

func TestLoginThrottle(t *testing.T) {
	h := loginHandler(t)
	c := signIn(t, h, "band", "pw")
	for i := 0; i < maxFailures; i++ {
		if rec := tryLogin(h, "203.0.113.5", "band", "falsch"); rec.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	if rec := tryLogin(h, "203.0.113.5", "band", "pw"); rec.Code != 429 {
		t.Errorf("after %d failures even the right password must wait: %d", maxFailures, rec.Code)
	}
	if rec := tryLogin(h, "203.0.113.6", "band", "pw"); rec.Code != 200 {
		t.Errorf("other clients are not affected: %d", rec.Code)
	}
	req := httptest.NewRequest("GET", "/api/session", nil)
	req.RemoteAddr = "203.0.113.5:1"
	req.AddCookie(c)
	if rec := do(h, req); rec.Code != 200 {
		t.Errorf("signed-in devices are not affected: %d", rec.Code)
	}
}

func TestUserAdministration(t *testing.T) {
	h := loginHandler(t)
	admin := signIn(t, h, "band", "pw")
	viewer := signIn(t, h, "buehne", "view")

	// Only admins.
	for _, c := range [][2]string{{"GET", "/api/users"}, {"POST", "/api/users"}, {"PUT", "/api/users/1"}, {"DELETE", "/api/users/1"}} {
		if rec := send(h, viewer, c[0], c[1], "{}"); rec.Code != 403 {
			t.Errorf("viewer %s %s: %d", c[0], c[1], rec.Code)
		}
	}
	const paula = `{"login":"Paula","name":"Paula","active":true,"bands":["second-band"],"editSetlists":true,"password":"lang genug!"}`
	rec := send(h, admin, "POST", "/api/users", paula)
	var u accounts.User
	json.Unmarshal(rec.Body.Bytes(), &u)
	if rec.Code != 200 || u.ID == 0 || strings.Contains(rec.Body.String(), "password") {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	for body, why := range map[string]string{
		paula: "duplicate login",
		`{"login":"x","bands":["second-band"],"password":"kurz"}`:                                  "short password",
		`{"login":"x","password":"lang genug!"}`:                                                   "no band",
		`{"login":"x","bands":["gibt-es-nicht"],"password":"lang genug!"}`:                         "unknown band",
		`{"login":"x","bands":["first-band","second-band"],"personId":7,"password":"lang genug!"}`: "substitute in two bands",
	} {
		if rec := send(h, admin, "POST", "/api/users", body); rec.Code != 400 {
			t.Errorf("%s: %d %s", why, rec.Code, rec.Body)
		}
	}

	c := signIn(t, h, "paula", "lang genug!")
	for _, x := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/bands/second-band/api/repertoire", "", 200},
		{"GET", "/api/repertoire", "", 403},
		{"GET", "/api/media/100", "", 403},
		{"POST", "/bands/second-band/api/editor/setlists", `{"gig":{"date":"2026-12-31"}}`, 201},
		{"POST", "/api/editor/setlists", `{"gig":{"date":"2026-12-31"}}`, 403},
		{"POST", "/bands/second-band/api/persons", `{"name":"X"}`, 403},
	} {
		if rec := send(h, c, x.method, x.path, x.body); rec.Code != x.want {
			t.Errorf("%s %s: %d, want %d", x.method, x.path, rec.Code, x.want)
		}
	}
	if body := send(h, c, "GET", "/api/bands", "").Body.String(); strings.Contains(body, "first-band") {
		t.Errorf("bands: %s", body)
	}

	// Changed rights count at once, without a new login.
	path := fmt.Sprintf("/api/users/%d", u.ID)
	if rec := send(h, admin, "PUT", path, `{"login":"paula","name":"Paula","active":true,"bands":["first-band"]}`); rec.Code != 200 {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, c, "GET", "/bands/second-band/api/repertoire", ""); rec.Code != 403 {
		t.Errorf("old band: %d", rec.Code)
	}
	if rec := send(h, c, "GET", "/api/repertoire", ""); rec.Code != 200 {
		t.Errorf("new band: %d", rec.Code)
	}
	if rec := send(h, admin, "PUT", path, `{"login":"paula","name":"Paula","active":false,"bands":["first-band"]}`); rec.Code != 200 {
		t.Fatalf("deactivate: %d", rec.Code)
	}
	if rec := send(h, c, "GET", "/api/repertoire", ""); rec.Code != 401 {
		t.Errorf("deactivated: %d", rec.Code)
	}
	if rec := send(h, admin, "DELETE", path, ""); rec.Code != 204 {
		t.Errorf("delete: %d", rec.Code)
	}

	// Several bands, with the same rights in all of them.
	rec = send(h, admin, "POST", "/api/users", `{"login":"lena","active":true,"bands":["second-band","first-band"],"editRepertoire":true,"password":"lang genug!"}`)
	json.Unmarshal(rec.Body.Bytes(), &u)
	if rec.Code != 200 || !slices.Equal(u.Bands, []string{"first-band", "second-band"}) {
		t.Fatalf("two bands: %d %s", rec.Code, rec.Body)
	}
	lena := signIn(t, h, "lena", "lang genug!")
	for _, base := range []string{"", "/bands/second-band"} {
		if rec := send(h, lena, "POST", base+"/api/persons", `{"name":"X"}`); rec.Code != 201 {
			t.Errorf("edit in %q: %d %s", base, rec.Code, rec.Body)
		}
	}

	// Admins only open the bands assigned to them, but go on managing all users and bands.
	own := func(bands string) {
		t.Helper()
		if rec := send(h, admin, "PUT", "/api/users/1", `{"login":"band","active":true,"admin":true,"bands":`+bands+`}`); rec.Code != 200 {
			t.Fatalf("own bands %s: %d %s", bands, rec.Code, rec.Body)
		}
	}
	own(`["second-band"]`)
	if rec := send(h, admin, "GET", "/api/repertoire", ""); rec.Code != 403 {
		t.Errorf("band taken away from the admin: %d", rec.Code)
	}
	if rec := send(h, admin, "POST", "/bands/second-band/api/persons", `{"name":"Y"}`); rec.Code != 201 {
		t.Errorf("band of the admin: %d", rec.Code)
	}
	own(`[]`)
	if rec := send(h, admin, "GET", "/api/bands", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("admin without bands: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, admin, "GET", "/api/users", ""); rec.Code != 200 {
		t.Errorf("users without bands: %d", rec.Code)
	}
	own(`["first-band","second-band"]`)

	// Admins cannot lock themselves out.
	if rec := send(h, admin, "DELETE", "/api/users/1", ""); rec.Code != 400 {
		t.Errorf("delete self: %d", rec.Code)
	}
	if rec := send(h, admin, "PUT", "/api/users/1", `{"login":"band","active":true,"bands":["first-band"]}`); rec.Code != 400 {
		t.Errorf("demote self: %d", rec.Code)
	}
}

func TestChangeOwnPassword(t *testing.T) {
	h := loginHandler(t)
	c := signIn(t, h, "buehne", "view")
	other := tryLogin(h, "", "buehne", "view").Result().Cookies()[0]
	if rec := send(h, c, "PUT", "/api/session/password", `{"current":"falsch","password":"ganz neues"}`); rec.Code != 400 {
		t.Fatalf("wrong current password: %d", rec.Code)
	}
	if rec := send(h, c, "PUT", "/api/session/password", `{"current":"view","password":"ganz neues"}`); rec.Code != 204 {
		t.Fatalf("change: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, c, "GET", "/api/session", ""); rec.Code != 200 {
		t.Errorf("this device stays signed in: %d", rec.Code)
	}
	if rec := send(h, other, "GET", "/api/session", ""); rec.Code != 401 {
		t.Errorf("other devices are signed out: %d", rec.Code)
	}
	if rec := tryLogin(h, "", "buehne", "view"); rec.Code != 401 {
		t.Errorf("old password: %d", rec.Code)
	}
}

func TestLoginThrottleIPv6(t *testing.T) {
	key := func(ip string) string {
		req := httptest.NewRequest("POST", "/api/login", nil)
		req.RemoteAddr = "127.0.0.1:1234" // the reverse proxy
		req.Header.Set("X-Forwarded-For", ip)
		return guardKey(req)
	}
	if a, b := key("2001:db8:0:1::1"), key("2001:db8:0:1:ffff::2"); a != b {
		t.Errorf("addresses of one connection are counted apart: %s, %s", a, b)
	}
	if a, b := key("2001:db8:0:1::1"), key("2001:db8:0:2::1"); a == b {
		t.Errorf("different connections are counted together: %s", a)
	}
	if a, b := key("203.0.113.9"), key("203.0.113.10"); a != "203.0.113.9" || a == b {
		t.Errorf("IPv4: %s, %s", a, b)
	}
}

// Without login there may be no admin account at all; users created to try them out must still go away.
func TestUsersWithoutLogin(t *testing.T) {
	store, err := accounts.Open(context.Background(), filepath.Join(t.TempDir(), "users.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h, err := New(Config{Bands: []Band{testBand(t, "first-band", "First Band")}, UI: fstest.MapFS{}, Accounts: store})
	if err != nil {
		t.Fatal(err)
	}
	for _, rights := range []string{`"bands":["first-band"]`, `"admin":true`} {
		var u accounts.User
		rec := send(h, nil, "POST", "/api/users", `{"login":"test","active":true,"password":"long enough",`+rights+`}`)
		if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil || rec.Code != 200 {
			t.Fatalf("create %s: %d %s", rights, rec.Code, rec.Body)
		}
		path := fmt.Sprintf("/api/users/%d", u.ID)
		if rec := send(h, nil, "PUT", path, `{"login":"test","name":"Test","active":false,`+rights+`}`); rec.Code != 200 {
			t.Errorf("block %s: %d %s", rights, rec.Code, rec.Body)
		}
		if rec := send(h, nil, "DELETE", path, ""); rec.Code != 204 {
			t.Errorf("delete %s: %d %s", rights, rec.Code, rec.Body)
		}
	}
}
