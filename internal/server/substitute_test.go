package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/editor"
)

// createSetlist enters a gig with one song and the given substitutes (JSON) and returns the ID of its setlist.
func createSetlist(t *testing.T, h http.Handler, admin *http.Cookie, occasion string, arrangement int, substitutes string) int64 {
	t.Helper()
	// A gig that is always still to come.
	rec := send(h, admin, "POST", "/api/editor/setlists", fmt.Sprintf(`{"gig":{"date":"2099-12-31","title":%q},"present":[1,2,3,4],"substitutes":[%s],
		"sections":[{"kind":"set","name":"Set 1","entries":[{"arrangementId":%d}]}]}`, occasion, substitutes, arrangement))
	var sl struct{ ID int64 }
	json.Unmarshal(rec.Body.Bytes(), &sl)
	if rec.Code != 201 || sl.ID == 0 {
		t.Fatalf("create setlist: %d %s", rec.Code, rec.Body)
	}
	return sl.ID
}

func TestSubstituteSeesOnlyOwnSetlists(t *testing.T) {
	h := loginHandler(t)
	admin := signIn(t, h, "band", "pw")

	// Tim (7) drums at one gig; at the other one it is somebody else.
	own := createSetlist(t, h, admin, "Mit Tim", 1, `{"personId":7,"role":"drums"}`)
	other := createSetlist(t, h, admin, "Ohne Tim", 3, `{"personId":5,"role":"vocal","replacesPersonId":1}`)
	for _, title := range []string{"Angels, Robbie Williams", "Black Velvet, Alannah Myles"} {
		if rec := send(h, admin, "POST", "/api/texts", fmt.Sprintf(`{"title":%q,"html":"<p>la</p>","mode":"voices"}`, title)); rec.Code != 201 {
			t.Fatalf("lyrics: %d %s", rec.Code, rec.Body)
		}
	}

	for body, why := range map[string]string{
		`{"login":"x","bands":["first-band"],"personId":1,"password":"lang genug!"}`:  "a member of the band",
		`{"login":"x","bands":["first-band"],"personId":99,"password":"lang genug!"}`: "unknown person",
	} {
		if rec := send(h, admin, "POST", "/api/users", body); rec.Code != 400 {
			t.Errorf("%s: %d %s", why, rec.Code, rec.Body)
		}
	}
	rec := send(h, admin, "POST", "/api/users", `{"login":"tim","active":true,"bands":["first-band"],"personId":7,"editSetlists":true,"password":"lang genug!"}`)
	var u accounts.User
	json.Unmarshal(rec.Body.Bytes(), &u)
	if rec.Code != 200 || u.PersonID != 7 || u.EditSetlists {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if body := send(h, admin, "GET", "/api/users", "").Body.String(); !strings.Contains(body, `{"id":7,"name":"Tim","active":true}`) || strings.Contains(body, `"name":"Mia"`) {
		t.Errorf("substitutes to choose from: %s", body)
	}

	tim := signIn(t, h, "tim", "lang genug!")
	for _, path := range []string{"/api/setlists", "/api/editor/setlists"} {
		if body := send(h, tim, "GET", path, "").Body.String(); !strings.Contains(body, "Mit Tim") || strings.Contains(body, "Ohne Tim") {
			t.Errorf("%s: %s", path, body)
		}
	}
	stage := func(id int64) string { return fmt.Sprintf("/api/setlists/e%d", id) }
	for _, x := range []struct {
		method, path string
		want         int
	}{
		{"GET", stage(own), 200},
		{"GET", stage(other), 404},
		{"GET", "/api/lyrics/Angels,%20Robbie%20Williams", 200},
		{"GET", "/api/lyrics/Black%20Velvet,%20Alannah%20Myles", 404},
		{"GET", "/api/me", 200},
		{"GET", "/api/settings", 200},
		// The setlist itself in the editor and in print.
		{"GET", fmt.Sprintf("/api/editor/setlists/%d", own), 200},
		{"GET", fmt.Sprintf("/api/editor/setlists/%d", other), 404},
		{"GET", "/api/repertoire", 200},
		{"GET", "/api/print/sizes", 200},
		{"GET", "/api/print/columns", 200},
		{"GET", "/api/print/widths", 200},
		{"PUT", "/api/print/sizes", 403},
		{"PUT", "/api/print/columns", 403},
		{"PUT", "/api/print/widths", 403},
		// All recordings, also of songs in other setlists.
		{"GET", "/api/recordings", 200},
		{"GET", "/api/recordings/unassigned", 200},
		{"GET", "/api/media", 200},
		{"GET", "/api/media/100", 200},
		// Nothing else.
		{"GET", "/api/editor/settings", 403},
		{"GET", "/api/persons", 403},
		{"GET", "/api/songs/1", 403},
		{"GET", "/api/texts", 403},
		{"GET", "/api/texts/1", 403},
		{"POST", "/api/setlists", 403},
		{"POST", "/api/editor/setlists", 403},
		{"PUT", fmt.Sprintf("/api/editor/setlists/%d", own), 403},
		{"DELETE", fmt.Sprintf("/api/editor/setlists/%d", own), 403},
		{"POST", "/api/recordings", 403},
		{"DELETE", "/api/media/files", 403},
		{"POST", "/api/media/scan", 403},
		{"GET", "/api/users", 403},
		{"GET", "/bands/second-band/api/setlists", 403},
		{"GET", "/bands/second-band/api/media/100", 403},
	} {
		if rec := send(h, tim, x.method, x.path, "{}"); rec.Code != x.want {
			t.Errorf("%s %s: %d, want %d", x.method, x.path, rec.Code, x.want)
		}
	}

	// Of the repertoire only the songs of the own setlists and the people in them, without the notes on other substitutes.
	repertoire := func() *editor.Repertoire {
		t.Helper()
		var rep editor.Repertoire
		if err := json.Unmarshal(send(h, tim, "GET", "/api/repertoire", "").Body.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		return &rep
	}
	if rec := send(h, admin, "POST", "/api/songs/bulk", `{"ids":[1],"set":{"readiness":{"5":"no","7":"prep"}}}`); rec.Code != 200 {
		t.Fatalf("readiness: %d %s", rec.Code, rec.Body)
	}
	rep := repertoire()
	if len(rep.Arrangements) != 1 || rep.Arrangements[0].ID != 1 || !maps.Equal(rep.Arrangements[0].Readiness, map[string]string{"7": "prep"}) {
		t.Errorf("songs: %+v", rep.Arrangements)
	}
	if !slices.ContainsFunc(rep.Persons, func(p editor.Person) bool { return p.ID == 7 }) ||
		slices.ContainsFunc(rep.Persons, func(p editor.Person) bool { return p.ID == 5 || p.ID == 6 }) {
		t.Errorf("people: %+v", rep.Persons)
	}

	// Entering or removing the substitute counts at once.
	version := 1
	enter := func(substitutes string) {
		t.Helper()
		rec := send(h, admin, "PUT", fmt.Sprintf("/api/editor/setlists/%d", other), fmt.Sprintf(`{"version":%d,"name":"Ohne Tim","gig":{"date":"2099-12-31"},"present":[1],
			"substitutes":[%s],"sections":[{"kind":"set","name":"Set 1","entries":[{"arrangementId":3}]}]}`, version, substitutes))
		if rec.Code != 200 {
			t.Fatalf("save setlist: %d %s", rec.Code, rec.Body)
		}
		version++
	}
	enter(`{"personId":7,"role":"drums"}`)
	if rec := send(h, tim, "GET", stage(other), ""); rec.Code != 200 {
		t.Errorf("entered: %d", rec.Code)
	}
	if rep := repertoire(); len(rep.Arrangements) != 2 {
		t.Errorf("songs of both setlists: %+v", rep.Arrangements)
	}
	enter("")
	if rec := send(h, tim, "GET", stage(other), ""); rec.Code != 404 {
		t.Errorf("removed: %d", rec.Code)
	}

	// Everybody else still sees all of them.
	if rec := send(h, signIn(t, h, "buehne", "view"), "GET", stage(other), ""); rec.Code != 200 {
		t.Errorf("viewer: %d", rec.Code)
	}
}
