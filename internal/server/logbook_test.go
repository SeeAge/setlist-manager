package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/SeeAge/setlist-manager/internal/distance"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/gcal"
)

func TestKindOf(t *testing.T) {
	for _, c := range []struct {
		title, words, meetings, kind string
		off                          bool
	}{
		{"Bandprobe", "", "", "rehearsal", false}, {"Rehearsal without Mia", "", "", "rehearsal", false}, {"Keine Probe", "", "", "rehearsal", true},
		{"Probe fällt aus", "", "", "rehearsal", true}, {"Proberaum aufräumen", "", "", "", false}, {"Probe im Proberaum", "", "", "rehearsal", false},
		{"Holiday", "", "", "", false}, {"Jam", "jam, Session", "", "rehearsal", false}, {"Late session", "jam, Session", "", "rehearsal", false}, {"Probe", "jam,", "", "", false},
		{"Bandmeeting", "", "", "meeting", false}, {"Meeting", "", "", "meeting", false}, {"Weihnachtsfeier", "", "", "meeting", false}, {"Meeting im Proberaum", "", "", "meeting", false},
		{"Meeting abgesagt", "", "", "meeting", true}, {"Probe und Meeting", "", "", "rehearsal", false}, {"Meeting", "", "plenum", "", false}, {"Plenum", "", "plenum", "meeting", false},
	} {
		if kind, off := kindOf(gcal.Entry{Title: c.title}, editor.Rehearsal{Words: c.words, Meetings: c.meetings}); kind != c.kind || kind != "" && off != c.off {
			t.Errorf("%q with %q, %q: %q %v", c.title, c.words, c.meetings, kind, off)
		}
	}
	if kind, _ := kindOf(gcal.Entry{Title: "Probe", GigID: 1}, editor.Rehearsal{}); kind != "" {
		t.Error("entry of a gig")
	}
}

func TestPlaceOfMeeting(t *testing.T) {
	const room = "Probenstraße 3, 12345 Musterstadt"
	for place, want := range map[string]bool{
		"Studio, Probenstr. 3, 12345 Musterstadt, Germany": true, "Probenstrasse 3": true, "Proberaum": true,
		"Musterstadt": false, "Probenstraße 31, 12345 Musterstadt": false, "": false,
	} {
		if got := isRoom(place, room); got != want {
			t.Errorf("isRoom(%q) = %v", place, got)
		}
	}
	if isRoom("Hall 1", "") {
		t.Error("no room")
	}
	for place, want := range map[string]string{" ": reasonNoPlace, "https://meet.example.org/x": reasonOnline, "Online": reasonOnline, "Pizzeria, Main Street 1": ""} {
		if got := placeReason(place); got != want {
			t.Errorf("placeReason(%q) = %q", place, got)
		}
	}
}

func TestLogbook(t *testing.T) {
	var added atomic.Bool // an entry that comes later
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			io.WriteString(w, `{"access_token":"a","refresh_token":"r","expires_in":3600,"scope":"https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/calendar.calendarlist.readonly"}`)
		case strings.HasSuffix(r.URL.Path, "/calendarList"):
			io.WriteString(w, `{"items":[{"id":"cal","summary":"Band","timeZone":"Europe/Berlin"}]}`)
		case r.Method == "GET":
			entry := func(id, title, day string) string {
				return fmt.Sprintf(`{"id":%q,"summary":%q,"start":{"dateTime":"%sT19:00:00+01:00"},"end":{"dateTime":"%sT22:00:00+01:00"}}`, id, title, day, day)
			}
			meeting := func(id, day, place string) string {
				return fmt.Sprintf(`{"id":%q,"summary":"Meeting","location":%q,"start":{"dateTime":"%sT18:00:00+01:00"},"end":{"dateTime":"%sT19:00:00+01:00"}}`, id, place, day, day)
			}
			last := ""
			if added.Load() {
				last = "," + meeting("n", "2025-03-01", "")
			}
			io.WriteString(w, `{"items":[`+strings.Join([]string{entry("a", "Probe", "2024-01-10"), entry("b", "Probe Technik", "2024-01-10"),
				entry("c", "Probe", "2024-01-17"), entry("d", "Keine Probe", "2024-01-24"), entry("e", "Holiday", "2024-01-25"), entry("f", "Probe", "2023-12-31"), entry("g", "Probe", "2025-01-08"),
				meeting("h", "2025-01-08", "Room 1"), meeting("i", "2025-01-15", "Room 1, Germany"), meeting("j", "2025-01-22", ""), meeting("k", "2025-01-29", "Hall 1, Germany"),
				meeting("l", "2025-02-05", "Pizzeria, Main Street 1"), meeting("m", "2025-02-12", "At Mia's")}, ",")+last+`]}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer google.Close()
	osm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			lon := map[string]string{"Home 1": "1", "Room 1": "2", "Hall 1": "4"}[r.URL.Query().Get("q")]
			if lon == "" {
				io.WriteString(w, `[]`)
				return
			}
			fmt.Fprintf(w, `[{"lat":"0","lon":"%s","display_name":"on the map","address":{"country_code":"de"}}]`, lon)
			return
		}
		var from, to, zero float64 // a street on which every degree is 10 km
		fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/route/"), "%f,%f;%f,%f", &from, &zero, &to, &zero)
		fmt.Fprintf(w, `{"code":"Ok","routes":[{"distance":%f}]}`, max(from-to, to-from)*10000)
	}))
	defer osm.Close()

	users := testAccounts(t)
	finder, err := distance.New(t.Context(), users.DB())
	if err != nil {
		t.Fatal(err)
	}
	first := testBand(t, "first-band", "First Band")
	first.Calendar = gcal.NewSync(gcal.NewClient("id", "s").WithServer(google.URL), first.Editor)
	t.Cleanup(first.Calendar.Close)
	if err := first.Calendar.Connect(t.Context(), "x", "y"); err != nil {
		t.Fatal(err)
	}
	if err := first.Calendar.Choose(t.Context(), "cal", "de", false); err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Bands: []Band{first, testBand(t, "second-band", "Second Band")}, BandFiles: noFolders{}, Distances: finder.WithServer(osm.URL),
		UI: fstest.MapFS{"index.html": {Data: []byte("app")}, "sw.js": {Data: []byte("x")}}, Accounts: users, RequireLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	admin := signIn(t, h, "band", "pw")
	var person struct {
		ID   int64
		Name string
	}
	if err := first.Editor.DB().QueryRow(`SELECT id, name FROM person WHERE is_member = 1 AND is_active = 1 ORDER BY id LIMIT 1`).Scan(&person.ID, &person.Name); err != nil {
		t.Fatal(err)
	}
	if rec := send(h, admin, "POST", "/api/users", fmt.Sprintf(`{"login":"someone","name":%q,"active":true,"bands":["first-band"],"password":"lang genug!"}`, person.Name+" Example")); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	me := signIn(t, h, "someone", "lang genug!")
	gig := func(date, state, address, attendance string) int64 {
		t.Helper()
		rec := send(h, admin, "POST", "/api/gigs", fmt.Sprintf(`{"date":%q,"state":%q,"address":%q,"title":"Gig","lineup":[{"personId":%d,"state":%q}]}`, date, state, address, person.ID, attendance))
		var g struct{ ID int64 }
		if json.Unmarshal(rec.Body.Bytes(), &g); rec.Code != 201 {
			t.Fatal(rec.Body)
		}
		return g.ID
	}
	there := gig("2024-02-01", "confirmed", "Hall 1", "present")
	gig("2024-02-02", "confirmed", "Hall 1", "absent")
	gig("2024-02-03", "cancelled", "Hall 1", "present")
	gig("2024-02-05", "cancelled_band", "Hall 1", "present")
	unknown := gig("2024-02-04", "confirmed", "Nowhere 7", "present")

	put := func(c *http.Cookie, path, body string, want int) {
		t.Helper()
		if rec := send(h, c, "PUT", path, body); rec.Code != want {
			t.Errorf("PUT %s %s: %d %s", path, body, rec.Code, rec.Body)
		}
	}
	loadYear := func(c *http.Cookie, band string, year int) logbook {
		t.Helper()
		for range 400 {
			var l logbook
			rec := send(h, c, "GET", fmt.Sprintf("/api/logbook?year=%d&band=%s", year, band), "")
			if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil || rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), `"problem":"pending"`) {
				return l
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("still pending")
		return logbook{}
	}
	loadBand := func(c *http.Cookie, band string) logbook { return loadYear(c, band, 2024) }
	load := func(c *http.Cookie) logbook { return loadBand(c, "first-band") }
	show := func(l logbook) string {
		out := []string{}
		for _, x := range l.Trips {
			s := x.Date[5:] + " " + x.Kind
			if x.Counts {
				s += " +"
			}
			if x.KM != nil {
				s += fmt.Sprintf(" %g", *x.KM)
			}
			out = append(out, strings.TrimSpace(s+" "+x.Reason+x.Problem))
		}
		return strings.Join(out, "|")
	}
	check := func(what, want string) {
		t.Helper()
		if got := show(load(me)); got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}

	l := load(me)
	if l.Band.Name != "First Band" || l.Band.PersonID != person.ID || !l.Band.Calendar || l.Home != "" {
		t.Errorf("band: %+v", l.Band)
	}
	for _, p := range l.Band.Persons {
		var member bool
		if first.Editor.DB().QueryRow(`SELECT is_member FROM person WHERE id = ?`, p.ID).Scan(&member); !member {
			t.Errorf("%s is no member, but can be chosen", p.Name)
		}
	}
	check("without addresses", "01-10 rehearsal + no-home|01-17 rehearsal + no-home|01-24 rehearsal cancelled|02-01 gig + no-home|02-02 gig absent|02-03 gig cancelled|02-04 gig + no-home|02-05 gig cancelled")

	put(me, "/api/session/home", `{"address":" Home  1 "}`, 204)
	put(me, "/api/bands/first-band/rehearsal", `{"address":"Room 1","words":""}`, 403)
	put(admin, "/api/bands/first-band/rehearsal", `{"address":"Room 1","words":""}`, 204)
	check("there and back", "01-10 rehearsal + 20|01-17 rehearsal + 20|01-24 rehearsal cancelled|02-01 gig + 60|02-02 gig absent|02-03 gig cancelled|02-04 gig + unknown-address|02-05 gig cancelled")

	// Meetings: only those at a place count, and one in the rehearsal room on the day of a rehearsal is no trip of its own.
	meetings := func(what, want string) {
		t.Helper()
		if got := show(loadYear(me, "first-band", 2025)); got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	meetings("meetings", "01-08 rehearsal + 20|01-08 meeting same-day|01-15 meeting + 20|01-22 meeting no-place|01-29 meeting + 60|02-05 meeting + unknown-place|02-12 meeting + by-hand")
	for _, body := range []string{`{"date":"2025-01-08","meeting":"18:00","counts":true,"km":5}`, `{"date":"2025-01-22","meeting":"18:00","counts":true}`, `{"date":"2025-01-29","meeting":"18:00","km":12}`} {
		put(me, "/api/logbook/trips", `{"band":"first-band",`+body[1:], 204)
	}
	added.Store(true)
	for _, c := range []struct {
		query string
		want  bool
	}{{"", false}, {"&reread=1", true}} {
		if rec := send(h, me, "GET", "/api/logbook?year=2025&band=first-band"+c.query, ""); strings.Contains(rec.Body.String(), "2025-03-01") != c.want {
			t.Errorf("new entry with %q: %s", c.query, rec.Body)
		}
	}
	added.Store(false)
	send(h, me, "GET", "/api/logbook?year=2025&band=first-band&reread=1", "")
	put(me, "/api/logbook/trips", `{"band":"first-band","date":"2025-01-08","meeting":"soon","counts":true}`, 400)
	meetings("changed meetings", "01-08 rehearsal + 20|01-08 meeting + 5 same-day|01-15 meeting + 20|01-22 meeting + no-placeby-hand|01-29 meeting + 12|02-05 meeting + unknown-place|02-12 meeting + by-hand")

	trip := func(gig int64, date, counts, via, km string) string {
		return fmt.Sprintf(`{"band":"first-band","gigId":%d,"date":%q,"counts":%s,"via":%q,"km":%s}`, gig, date, counts, via, km)
	}
	put(me, "/api/logbook/trips", trip(0, "2024-01-17", "false", "", "null"), 204)
	put(me, "/api/logbook/trips", trip(there, "2024-02-01", "null", "both", "null"), 204)
	put(me, "/api/logbook/trips", trip(unknown, "", "null", "", "33.5"), 204)
	check("changed", "01-10 rehearsal + 20|01-17 rehearsal|01-24 rehearsal cancelled|02-01 gig + 60|02-02 gig absent|02-03 gig cancelled|02-04 gig + 33.5 unknown-address|02-05 gig cancelled")
	// Room 1 is on the way to Hall 1. With the room behind the house the detour shows.
	put(admin, "/api/bands/first-band/rehearsal", `{"address":"Hall 1","words":""}`, 204)
	addresses := []string{}
	for _, x := range load(me).Trips {
		addresses = append(addresses, x.Kind+" "+x.Address)
	}
	if got := strings.Join(addresses, "|"); got != "rehearsal Hall 1|rehearsal Hall 1|rehearsal Hall 1|gig Hall 1|gig Hall 1|gig Hall 1|gig Nowhere 7|gig Hall 1" {
		t.Errorf("addresses: %s", got)
	}
	put(me, "/api/session/home", `{"address":"Room 1"}`, 204)
	put(admin, "/api/bands/first-band/rehearsal", `{"address":"Home 1","words":""}`, 204)
	if got := show(load(me)); !strings.Contains(got, "02-01 gig + 80") { // 2→1→4 and back
		t.Errorf("both ways: %s", got)
	}
	put(me, "/api/logbook/trips", trip(there, "", "null", "there", "null"), 204)
	if got := show(load(me)); !strings.Contains(got, "02-01 gig + 60") { // 2→1→4→2
		t.Errorf("on the way there: %s", got)
	}

	for _, bad := range []string{trip(there, "", "null", "x", "null"), trip(there, "", "null", "", "-1"), trip(0, "yesterday", "false", "", "null")} {
		put(me, "/api/logbook/trips", bad, 400)
	}
	put(me, "/api/logbook/trips", trip(99999, "", "false", "", "null"), 404)
	put(me, "/api/logbook/trips", strings.Replace(trip(there, "", "false", "", "null"), "first", "second", 1), 404)

	// Everybody has a log of their own; nobody sees the address of somebody else.
	if rec := send(h, admin, "GET", "/api/logbook?year=2024&band=first-band", ""); strings.Contains(rec.Body.String(), "33.5") || !strings.Contains(rec.Body.String(), `"home":""`) {
		t.Errorf("admin: %s", rec.Body)
	}
	if l := load(admin); l.Band.PersonID != 0 || len(l.Trips) != 0 {
		t.Errorf("an account without a person: %+v", l)
	}
	put(admin, "/api/logbook/bands/first-band", fmt.Sprintf(`{"personId":%d}`, person.ID), 204)
	if l := load(admin); len(l.Trips) == 0 {
		t.Error("no trips after choosing a person")
	}
	// Every band has a log of its own.
	if l := loadBand(admin, "second-band"); l.Band.ID != "second-band" || l.Band.PersonID != 0 || len(l.Trips) != 0 {
		t.Errorf("second band: %+v", l)
	}
	for _, path := range []string{"/api/logbook?year=2024&band=second-band", "/api/logbook?year=2024"} {
		if rec := send(h, me, "GET", path, ""); rec.Code != 404 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	put(me, "/api/logbook/bands/first-band", `{"personId":0}`, 204)
	check("not in this band", "")
	put(me, "/api/logbook/bands/second-band", `{"personId":0}`, 404)

	if rec := send(h, nil, "GET", "/api/logbook", ""); rec.Code != 401 {
		t.Errorf("without login: %d", rec.Code)
	}
	send(h, admin, "POST", "/api/users", `{"login":"tim","active":true,"bands":["first-band"],"personId":7,"password":"lang genug!"}`)
	if rec := send(h, signIn(t, h, "tim", "lang genug!"), "GET", "/api/logbook", ""); rec.Code != 403 {
		t.Errorf("substitute: %d", rec.Code)
	}

	// Deleting the user takes everything along.
	var list struct {
		Users []struct {
			ID    int64
			Login string
		}
	}
	json.Unmarshal(send(h, admin, "GET", "/api/users", "").Body.Bytes(), &list)
	for _, u := range list.Users {
		if u.Login == "someone" {
			send(h, admin, "DELETE", fmt.Sprintf("/api/users/%d", u.ID), "")
		}
	}
	var n int
	first.Editor.DB().QueryRow(`SELECT count(*) FROM trip`).Scan(&n)
	var homes int
	users.DB().QueryRow(`SELECT (SELECT count(*) FROM home) + (SELECT count(*) FROM route WHERE from_query LIKE 'Room 1%')`).Scan(&homes)
	if n != 0 || homes != 0 {
		t.Errorf("left over: %d trips, %d addresses", n, homes)
	}
}
