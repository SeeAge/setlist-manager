package gcal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
)

// google is a stand-in for the calendar API. It keeps the entries as Google does and notes who would get mails.
type google struct {
	t       *testing.T
	entries map[string]map[string]any
	mails   []string // "<method> <title>" of every change with sendUpdates=all
	writes  int
	refused bool // the sign-in is no longer valid
}

func (g *google) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, v any) { w.WriteHeader(status); json.NewEncoder(w).Encode(v) }
	if r.URL.Path == "/token" {
		if g.refused {
			answer(400, map[string]any{"error": "invalid_grant"})
			return
		}
		answer(200, map[string]any{"access_token": "a", "refresh_token": "r", "expires_in": 3600, "scope": scopes})
		return
	}
	if r.Header.Get("Authorization") != "Bearer a" {
		g.t.Errorf("no access token: %s", r.URL)
	}
	if r.URL.Path == "/api/users/me/calendarList" {
		answer(200, map[string]any{"items": []any{map[string]any{"id": "band@group", "summary": "Band", "timeZone": "Europe/Berlin"}}})
		return
	}
	id, ok := strings.CutPrefix(r.URL.Path, "/api/calendars/band@group/events")
	if !ok {
		g.t.Errorf("unexpected request %s", r.URL)
	}
	id = strings.TrimPrefix(id, "/")
	var in map[string]any
	json.NewDecoder(r.Body).Decode(&in)
	entry := g.entries[id]
	if r.Method != "GET" {
		g.writes++
		if r.URL.Query().Get("sendUpdates") == "all" {
			title, _ := in["summary"].(string)
			g.mails = append(g.mails, r.Method+" "+title)
		}
	}
	switch {
	case r.Method == "GET" && id == "":
		list := []any{}
		for _, e := range g.entries {
			list = append(list, e)
		}
		answer(200, map[string]any{"items": list})
	case r.Method == "POST":
		id = in["id"].(string)
		if g.entries[id] != nil {
			answer(409, nil)
			return
		}
		g.entries[id] = in
		answer(200, in)
	case entry == nil:
		answer(404, nil)
	case r.Method == "PATCH":
		for k, v := range in {
			entry[k] = v
		}
		answer(200, entry)
	case r.Method == "DELETE":
		delete(g.entries, id)
		w.WriteHeader(204)
	default:
		answer(200, entry)
	}
}

func (g *google) titles() []string {
	out := []string{}
	for _, e := range g.entries {
		out = append(out, e["summary"].(string))
	}
	slices.Sort(out)
	return out
}

func (g *google) entry(prefix string) map[string]any {
	g.t.Helper()
	for _, e := range g.entries {
		if strings.HasPrefix(e["summary"].(string), prefix) {
			return e
		}
	}
	g.t.Fatalf("no entry %q in %v", prefix, g.titles())
	return nil
}

func guestsOf(e map[string]any) string {
	out := []string{}
	list, _ := e["attendees"].([]any)
	for _, a := range list {
		a := a.(map[string]any)
		out = append(out, strings.TrimSpace(a["email"].(string)+" "+func() string { s, _ := a["responseStatus"].(string); return s }()))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func setup(t *testing.T) (*google, *Sync, *editor.Store) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	db.LoadDemo(ctx, d)
	// Mia, Lena, Nora and Ben are the band, Tim (7) is a substitute.
	d.Exec(`UPDATE person SET email = 'Mia@example.org' WHERE id = 1`)
	d.Exec(`UPDATE person SET email = 'lena@example.org' WHERE id = 2`)
	d.Exec(`UPDATE person SET email = 'tim@example.org' WHERE id = 7`)
	g := &google{t: t, entries: map[string]map[string]any{}}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	store := editor.NewStore(d)
	s := newSync(NewClient("id", "secret").WithServer(srv.URL), store)
	s.now = func() time.Time { return time.Date(2027, 5, 1, 12, 0, 0, 0, time.UTC) }
	if err := s.Connect(ctx, "code", "https://example.org/x"); err != nil {
		t.Fatal(err)
	}
	return g, s, store
}

func gig(date, state string) *editor.GigDetail {
	return &editor.GigDetail{Date: date, State: state, Title: "Summer party", Venue: "Town hall", Address: "Main Street 1", ArriveTime: "16:00", SoundcheckTime: "17:30",
		StartTime: "20:00", TargetDurationSec: 4 * 3600, PA: "house", Backline: "own", Fee: "1000", Notes: "internal",
		Lineup:      []editor.Attendance{{PersonID: 1, State: "present"}, {PersonID: 2, State: "present"}, {PersonID: 3, State: "absent"}, {PersonID: 4, State: "open"}},
		Substitutes: []editor.Substitute{{PersonID: 7, Role: "drums"}}}
}

func TestSyncGig(t *testing.T) {
	ctx := context.Background()
	g, s, store := setup(t)
	if err := s.Choose(ctx, "band@group", "de", true); err != nil {
		t.Fatal(err)
	}
	sync := func() {
		t.Helper()
		g.mails, g.writes = nil, 0
		s.Now(ctx)
		if st, _ := s.Status(ctx); st.Error != nil || st.SyncAt == 0 {
			t.Fatalf("status: %+v", st)
		}
	}
	past, _ := store.CreateGig(ctx, gig("2027-04-30", "confirmed"), "t")
	x, err := store.CreateGig(ctx, gig("2027-06-05", "inquiry"), "t")
	if err != nil {
		t.Fatal(err)
	}
	sync()
	if got := strings.Join(g.titles(), "|"); got != "Anfrage: Summer party - Town hall (ohne Nora)|Sound-Check|Vor-Ort" || len(g.mails) != 0 {
		t.Fatalf("inquiry: %s, mails %v", got, g.mails)
	}
	main := g.entry("Anfrage")
	raw, _ := json.Marshal(main)
	for _, want := range []string{`"2027-06-05T20:00:00"`, `"2027-06-06T00:00:00"`, `"Europe/Berlin"`, `"location":"Main Street 1"`, `PA: house\nBackline: own`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s missing in %s", want, raw)
		}
	}
	if strings.Contains(string(raw), "1000") || strings.Contains(string(raw), "internal") || guestsOf(main) != "" {
		t.Errorf("too much in %s", raw)
	}
	raw, _ = json.Marshal([]any{g.entry("Vor-Ort"), g.entry("Sound-Check")})
	for _, want := range []string{"T16:00:00", "T17:30:00", "T18:00:00"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s missing in %s", want, raw)
		}
	}
	if sync(); g.writes != 0 {
		t.Errorf("%d writes without a change", g.writes)
	}

	// Confirmed: whoever takes part and has an address is invited, once.
	change := func(f func(*editor.GigDetail)) {
		t.Helper()
		f(x)
		if x, err = store.SaveGig(ctx, x.ID, x, true, "t"); err != nil {
			t.Fatal(err)
		}
		sync()
	}
	change(func(d *editor.GigDetail) { d.State = "confirmed" })
	if got := guestsOf(main); got != "lena@example.org, mia@example.org, tim@example.org" || len(g.mails) != 1 {
		t.Fatalf("confirmed: %s, mails %v", got, g.mails)
	}

	// Answers and guests from the calendar stay; what does not concern the guests sends no mail.
	list := main["attendees"].([]any)
	list[0].(map[string]any)["responseStatus"] = "accepted"
	main["attendees"] = append(list, map[string]any{"email": "friend@example.org"})
	change(func(d *editor.GigDetail) { d.Mixer = "Kim" })
	if got := guestsOf(main); got != "friend@example.org, lena@example.org accepted, mia@example.org, tim@example.org" || len(g.mails) != 0 {
		t.Errorf("description: %s, mails %v", got, g.mails)
	}
	change(func(d *editor.GigDetail) {
		d.StartTime, d.Lineup[0].State = "21:00", "absent"
	})
	if got := guestsOf(main); got != "friend@example.org, lena@example.org accepted, tim@example.org" || len(g.mails) != 1 {
		t.Errorf("without Mia: %s, mails %v", got, g.mails)
	}

	// No time: a whole day. An entry somebody has deleted comes back with the next change.
	clear(g.entries)
	change(func(d *editor.GigDetail) { d.StartTime = "" })
	main = g.entry("Bestätigt")
	if start := main["start"].(map[string]any); start["date"] != "2027-06-05" || start["dateTime"] != nil {
		t.Errorf("whole day: %v", start)
	}
	change(func(d *editor.GigDetail) { d.State = "cancelled" })
	if len(g.entries) != 0 || len(g.mails) != 1 || !strings.HasPrefix(g.mails[0], "DELETE") {
		t.Errorf("cancelled: %v, mails %v", g.titles(), g.mails)
	}
	change(func(d *editor.GigDetail) { d.State = "cancelled_band" })
	if len(g.entries) != 0 {
		t.Errorf("cancelled by the band: %v", g.titles())
	}
	change(func(d *editor.GigDetail) { d.State = "confirmed" })
	if main = g.entry("Bestätigt"); guestsOf(main) != "lena@example.org, tim@example.org" || len(g.mails) != 1 {
		t.Errorf("confirmed again: %s, mails %v", guestsOf(main), g.mails)
	}

	// A new gig that gets the ID of a deleted one is another entry.
	if err := store.DeleteGig(ctx, x.ID, "t"); err != nil {
		t.Fatal(err)
	}
	y, _ := store.CreateGig(ctx, &editor.GigDetail{Date: "2027-07-01", Title: "New"}, "t")
	if y.ID != x.ID {
		t.Fatalf("the test needs the same ID: %d %d", y.ID, x.ID)
	}
	store.DB().Exec(`UPDATE gig SET created_at = 'later' WHERE id = ?`, y.ID)
	sync()
	if got := strings.Join(g.titles(), "|"); got != "Anfrage: New" || len(g.mails) != 1 || !strings.HasPrefix(g.mails[0], "DELETE") {
		t.Errorf("deleted: %s, mails %v", got, g.mails)
	}
	_ = past
}

func TestFirstSyncAndEntries(t *testing.T) {
	ctx := context.Background()
	g, s, store := setup(t)
	g.entries["x"] = map[string]any{"id": "x", "summary": "Holiday", "start": map[string]any{"date": "2027-06-01"}, "end": map[string]any{"date": "2027-06-06"},
		"creator": map[string]any{"email": "mia@example.org"}, "htmlLink": "https://calendar.google.com/x"}
	store.CreateGig(ctx, gig("2027-06-05", "confirmed"), "t")
	store.CreateGig(ctx, gig("2027-06-06", "confirmed"), "t")
	store.CreateGig(ctx, gig("2027-06-08", "cancelled"), "t")
	p, err := s.Preview(ctx, "band@group")
	if err != nil || p.Gigs != 2 || p.Guests != 3 || len(p.Days) != 1 || p.Days[0].Date != "2027-06-05" || p.Days[0].Entries[0] != "Holiday" || g.writes != 0 {
		t.Fatalf("preview: %+v %v, %d writes", p, err, g.writes)
	}
	if err := s.Choose(ctx, "other", "de", false); err == nil {
		t.Error("a calendar the account does not have was accepted")
	}
	s.Choose(ctx, "band@group", "de", false)
	s.Now(ctx)
	if len(g.entries) != 7 || len(g.mails) != 0 || guestsOf(g.entry("Bestätigt")) == "" {
		t.Fatalf("quiet start: %d entries, mails %v", len(g.entries), g.mails)
	}
	// Gigs confirmed after that do send mails.
	store.CreateGig(ctx, gig("2027-06-07", "confirmed"), "t")
	if s.Now(ctx); len(g.mails) != 1 {
		t.Errorf("mails after the start: %v", g.mails)
	}

	for _, e := range g.entries { // Google answers with the offset
		for _, k := range []string{"start", "end"} {
			if at, _ := e[k].(map[string]any)["dateTime"].(string); at != "" {
				e[k].(map[string]any)["dateTime"] = at + "+02:00"
			}
		}
	}
	list, err := s.Entries(ctx, "2027-06-05", "2027-06-05")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(e Entry) bool { return e.Title == "Holiday" })
	if e := list[i]; e.Who != "Mia" || e.End != "2027-06-05" || e.GigID != 0 || e.Part != "" {
		t.Errorf("holiday: %+v", e)
	}
	i = slices.IndexFunc(list, func(e Entry) bool { return e.Part == "gig" })
	if e := list[i]; e.GigID == 0 || !strings.HasSuffix(e.Start, "T20:00") {
		t.Errorf("gig: %+v", e)
	}

	// The access is gone: an error to show, and nothing is lost. After disconnecting the entries stay.
	g.refused = true
	clear(s.client.access)
	s.Now(ctx)
	if st, _ := s.Status(ctx); st.Error == nil || st.Error.Error() != ErrSignIn.Error() {
		t.Errorf("status: %+v", st)
	}
	n := len(g.entries)
	s.Disconnect(ctx)
	g.refused, g.writes = false, 0
	s.Connect(ctx, "code", "x")
	s.Choose(ctx, "band@group", "de", true)
	if s.Now(ctx); len(g.entries) != n || g.writes != 0 {
		t.Errorf("connected again: %d entries instead of %d, %d writes", len(g.entries), n, g.writes)
	}
}

func TestNight(t *testing.T) {
	d := gig("2027-12-31", "confirmed")
	d.ArriveTime, d.SoundcheckTime, d.StartTime, d.TargetDurationSec = "21:00", "", "00:30", 0
	list := eventsOf(*d, nil, nil, languages["en"])
	if len(list) != 2 || list[0].End != "2028-01-01T00:30:00" || list[1].Start != "2028-01-01T00:30:00" || list[1].End != "2028-01-01T03:30:00" {
		t.Errorf("%+v", list)
	}
}
