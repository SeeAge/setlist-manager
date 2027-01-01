package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

func TestWhoSeesWhatOfAGig(t *testing.T) {
	h := loginHandler(t)
	admin := signIn(t, h, "band", "pw")
	body := `{"date":"2027-05-01","title":"%s","address":"Main Street 1","organizer":"The club","notes":"internal","pa":"house","fee":"1000","substitutes":[%s]}`
	var gig, other editor.GigDetail
	for g, text := range map[*editor.GigDetail]string{&gig: fmt.Sprintf(body, "With Tim", `{"personId":7,"role":"drums"}`), &other: fmt.Sprintf(body, "Without", "")} {
		rec := send(h, admin, "POST", "/api/gigs", text)
		json.Unmarshal(rec.Body.Bytes(), g)
		if rec.Code != 201 || g.ID == 0 || g.Fee != "1000" {
			t.Fatalf("create: %d %s", rec.Code, rec.Body)
		}
	}
	for _, u := range []string{`{"login":"editor","editSetlists":true`, `{"login":"viewer"`, `{"login":"manager","editSetlists":true,"seeTerms":true`, `{"login":"treasurer","seeTerms":true`, `{"login":"tim","personId":7`} {
		if rec := send(h, admin, "POST", "/api/users", u+`,"active":true,"bands":["first-band"],"password":"lang genug!"}`); rec.Code != 200 {
			t.Fatalf("user: %d %s", rec.Code, rec.Body)
		}
	}
	path := fmt.Sprintf("/api/gigs/%d", gig.ID)

	// Editors change gigs but neither see nor lose the fee.
	ed := signIn(t, h, "editor", "lang genug!")
	if got := send(h, ed, "GET", "/api/gigs", "").Body.String(); !strings.Contains(got, "The club") || strings.Contains(got, "1000") {
		t.Errorf("editor: %s", got)
	}
	gig.Fee, gig.Title = "1", "Changed"
	data, _ := json.Marshal(gig)
	if rec := send(h, ed, "PUT", path, string(data)); rec.Code != 200 || strings.Contains(rec.Body.String(), "1000") {
		t.Errorf("save: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, ed, "PUT", path, string(data)); rec.Code != 409 {
		t.Errorf("outdated: %d %s", rec.Code, rec.Body)
	}
	if got := send(h, admin, "GET", "/api/gigs", "").Body.String(); !strings.Contains(got, "Changed") || strings.Count(got, `"fee":"1000"`) != 2 {
		t.Errorf("after the editor: %s", got)
	}

	viewer := signIn(t, h, "viewer", "lang genug!")
	if got := send(h, viewer, "GET", "/api/gigs", "").Body.String(); !strings.Contains(got, "The club") || strings.Contains(got, "1000") {
		t.Errorf("viewer: %s", got)
	}

	// With the right to it, everybody sees the fee, and whoever edits gigs changes it.
	if got := send(h, signIn(t, h, "treasurer", "lang genug!"), "GET", "/api/gigs", "").Body.String(); strings.Count(got, `"fee":"1000"`) != 2 {
		t.Errorf("with the right: %s", got)
	}
	other.Fee = "1200"
	otherData, _ := json.Marshal(other)
	otherPath := fmt.Sprintf("/api/gigs/%d", other.ID)
	if rec := send(h, signIn(t, h, "treasurer", "lang genug!"), "PUT", otherPath, string(otherData)); rec.Code != 403 {
		t.Errorf("seeing is not editing: %d", rec.Code)
	}
	if rec := send(h, signIn(t, h, "manager", "lang genug!"), "PUT", otherPath, string(otherData)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"fee":"1200"`) {
		t.Errorf("fee: %d %s", rec.Code, rec.Body)
	}

	tim := signIn(t, h, "tim", "lang genug!")
	got := send(h, tim, "GET", "/api/gigs", "").Body.String()
	for _, hidden := range []string{"Without", "The club", "internal", "house", "1000", "Paula"} {
		if strings.Contains(got, hidden) {
			t.Errorf("substitute sees %q: %s", hidden, got)
		}
	}
	for _, shown := range []string{"Changed", "Main Street 1", `"name":"Tim"`, `"name":"Mia"`} {
		if !strings.Contains(got, shown) {
			t.Errorf("substitute misses %q: %s", shown, got)
		}
	}
	for _, c := range []struct {
		method, path, body string
	}{{"PUT", path, string(data)}, {"POST", "/api/gigs", `{}`}, {"DELETE", path, ""}} {
		if rec := send(h, viewer, c.method, c.path, c.body); rec.Code != 403 {
			t.Errorf("viewer %s: %d", c.method, rec.Code)
		}
		if rec := send(h, tim, c.method, c.path, c.body); rec.Code != 403 {
			t.Errorf("substitute %s: %d", c.method, rec.Code)
		}
	}
	if rec := send(h, ed, "DELETE", path, ""); rec.Code != 204 {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
}
