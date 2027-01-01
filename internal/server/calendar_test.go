package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/gcal"
)

type noFolders struct{ BandFiles }

func (noFolders) Deleted(context.Context) ([]DeletedBand, error) { return nil, nil }
func (noFolders) Music() string                                  { return "" }

func TestGoogleCalendar(t *testing.T) {
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			io.WriteString(w, `{"access_token":"a","refresh_token":"secret-refresh","expires_in":3600,"scope":"https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/calendar.calendarlist.readonly"}`)
		case strings.HasSuffix(r.URL.Path, "/calendarList"):
			io.WriteString(w, `{"items":[{"id":"cal","summary":"Band","timeZone":"Europe/Berlin"}]}`)
		default:
			io.WriteString(w, `{"items":[{"id":"x","summary":"Holiday","start":{"date":"2027-06-01"},"end":{"date":"2027-06-08"},"creator":{"email":"mia@example.org"}}]}`)
		}
	}))
	defer google.Close()
	first := testBand(t, "first-band", "First Band")
	first.Calendar = gcal.NewSync(gcal.NewClient("id", "s").WithServer(google.URL), first.Editor)
	t.Cleanup(first.Calendar.Close)
	h, err := New(Config{Bands: []Band{first, testBand(t, "second-band", "Second Band")}, BandFiles: noFolders{},
		UI: fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}}, Accounts: testAccounts(t), RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	admin, viewer := signIn(t, h, "band", "pw"), signIn(t, h, "buehne", "view")
	const path = "/api/bands/first-band/calendar"
	const days = "/api/calendar?from=2027-06-05&to=2027-06-05"

	if body := send(h, viewer, "GET", days, "").Body.String(); !strings.Contains(body, `"connected":false`) {
		t.Errorf("before: %s", body)
	}
	if rec := send(h, viewer, "POST", path+"/connect", `{"origin":"https://band.example.org"}`); rec.Code != 403 {
		t.Errorf("connect as viewer: %d", rec.Code)
	}
	if rec := send(h, admin, "POST", "/api/bands/second-band/calendar/connect", `{"origin":"https://band.example.org"}`); rec.Code != 404 {
		t.Errorf("band without access: %d", rec.Code)
	}
	for _, origin := range []string{"", "https://band.example.org/x", "javascript:x"} {
		if rec := send(h, admin, "POST", path+"/connect", `{"origin":"`+origin+`"}`); rec.Code != 400 {
			t.Errorf("origin %q: %d", origin, rec.Code)
		}
	}
	begin := func() string {
		var a struct{ URL string }
		json.Unmarshal(send(h, admin, "POST", path+"/connect", `{"origin":"https://band.example.org"}`).Body.Bytes(), &a)
		u, _ := url.Parse(a.URL)
		if got := u.Query().Get("redirect_uri"); got != "https://band.example.org/api/google/callback" {
			t.Fatalf("redirect: %q", got)
		}
		return u.Query().Get("state")
	}
	back := func(c *http.Cookie, state string) string {
		return send(h, c, "GET", "/api/google/callback?code=x&state="+state, "").Header().Get("Location")
	}
	if got := back(admin, "invented"); got != "/#/bands?calendar=expired" {
		t.Errorf("invented state: %s", got)
	}
	if got := back(viewer, begin()); got != "/#/bands?calendar=expired" {
		t.Errorf("somebody else: %s", got)
	}
	state := begin()
	if got := back(admin, state); got != "/#/bands?calendar=first-band" {
		t.Errorf("sign-in: %s", got)
	}
	if got := back(admin, state); got != "/#/bands?calendar=expired" {
		t.Errorf("the same state again: %s", got)
	}
	if rec := send(h, admin, "PUT", path, `{"calendar":"cal","language":"de","invite":false}`); rec.Code != 204 {
		t.Fatalf("choose: %d %s", rec.Code, rec.Body)
	}
	if body := send(h, admin, "GET", "/api/bands/manage", "").Body.String(); !strings.Contains(body, `"name":"Band"`) || strings.Contains(body, "secret-refresh") {
		t.Errorf("manage: %s", body)
	}
	// Everybody in the band sees the entries, but no mail addresses.
	if body := send(h, viewer, "GET", days, "").Body.String(); !strings.Contains(body, "Holiday") || strings.Contains(body, "@") {
		t.Errorf("entries: %s", body)
	}
	if rec := send(h, viewer, "GET", "/api/calendar?from=2027-01-01&to=2029-01-01", ""); rec.Code != 400 {
		t.Errorf("too long: %d", rec.Code)
	}
	send(h, admin, "POST", "/api/users", `{"login":"tim","active":true,"bands":["first-band"],"personId":7,"password":"lang genug!"}`)
	if rec := send(h, signIn(t, h, "tim", "lang genug!"), "GET", days, ""); rec.Code != 403 {
		t.Errorf("substitute: %d", rec.Code)
	}
}

func TestEmailOfPersons(t *testing.T) {
	h := loginHandler(t)
	admin, viewer := signIn(t, h, "band", "pw"), signIn(t, h, "buehne", "view")
	save := func(email string) int {
		return send(h, admin, "PUT", "/api/persons/7", `{"name":"Tim","active":true,"roles":["drums"],"email":`+email+`}`).Code
	}
	if code := save(`" tim@example.org "`); code != 200 {
		t.Fatalf("save: %d", code)
	}
	for _, bad := range []string{`"tim"`, `"Tim <tim@example.org>"`, `"a@b.org, c@d.org"`} {
		if code := save(bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	save("null") // from somebody who may not see it: unchanged
	if body := send(h, admin, "GET", "/api/persons", "").Body.String(); !strings.Contains(body, `"email":"tim@example.org"`) {
		t.Errorf("admin: %s", body)
	}
	if body := send(h, viewer, "GET", "/api/persons", "").Body.String(); strings.Contains(body, "tim@") {
		t.Errorf("viewer: %s", body)
	}
}
