package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

func TestWhoSeesAndSplitsFees(t *testing.T) {
	h := loginHandler(t)
	admin := signIn(t, h, "band", "pw")
	var gig editor.GigDetail
	json.Unmarshal(send(h, admin, "POST", "/api/gigs", `{"date":"2027-05-01","state":"confirmed","title":"Party","substitutes":[{"personId":7,"role":"drums"}]}`).Body.Bytes(), &gig)
	for _, u := range []string{`{"login":"editor","editSetlists":true`, `{"login":"manager","editSetlists":true,"seeTerms":true`, `{"login":"treasurer","seeTerms":true`, `{"login":"tim","personId":7`} {
		if rec := send(h, admin, "POST", "/api/users", u+`,"active":true,"bands":["first-band"],"password":"lang genug!"}`); rec.Code != 200 {
			t.Fatalf("user: %d %s", rec.Code, rec.Body)
		}
	}
	path := fmt.Sprintf("/api/fees/%d", gig.ID)
	const body = `{"version":0,"amount":90000,"band":10000,"shares":[{"personId":1,"included":true},{"personId":2,"included":true}]}`
	for _, c := range []struct {
		user      string
		get, save int
	}{{"editor", 403, 403}, {"tim", 403, 403}, {"treasurer", 200, 403}, {"manager", 200, 200}} {
		user := signIn(t, h, c.user, "lang genug!")
		if rec := send(h, user, "GET", "/api/fees", ""); rec.Code != c.get {
			t.Errorf("%s sees: %d", c.user, rec.Code)
		}
		if rec := send(h, user, "PUT", path, body); rec.Code != c.save {
			t.Errorf("%s saves: %d %s", c.user, rec.Code, rec.Body)
		}
		if rec := send(h, user, "DELETE", path+"?version=9", ""); (rec.Code == 403) != (c.save == 403) {
			t.Errorf("%s removes: %d", c.user, rec.Code)
		}
	}
	if got := send(h, admin, "GET", "/api/fees", "").Body.String(); !strings.Contains(got, `"amount":40000`) {
		t.Errorf("split: %s", got)
	}
	if rec := send(h, admin, "PUT", path, body); rec.Code != 409 {
		t.Errorf("outdated: %d", rec.Code)
	}
	if rec := send(h, admin, "DELETE", path+"?version=1", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"version":0`) {
		t.Errorf("remove: %d %s", rec.Code, rec.Body)
	}
}
