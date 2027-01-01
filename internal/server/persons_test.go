package server

import (
	"testing"
)

func TestDeletePerson(t *testing.T) {
	h := loginHandler(t)
	admin := signIn(t, h, "band", "pw")
	for _, user := range []string{`{"login":"tim","active":true,"bands":["first-band"],"personId":7,"password":"lang genug!"}`,
		`{"login":"viewer","active":true,"bands":["first-band"],"password":"lang genug!"}`} {
		if rec := send(h, admin, "POST", "/api/users", user); rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	tim, viewer := signIn(t, h, "tim", "lang genug!"), signIn(t, h, "viewer", "lang genug!")
	if rec := send(h, viewer, "DELETE", "/api/persons/7", ""); rec.Code != 403 {
		t.Errorf("viewer: %d", rec.Code)
	}
	if rec := send(h, admin, "DELETE", "/api/persons/1", ""); rec.Code != 400 {
		t.Errorf("singer of the band: %d", rec.Code)
	}
	// The same id in another band is somebody else: the account stays.
	for _, x := range []struct {
		base string
		want int
	}{{"/bands/second-band", 200}, {"", 401}} {
		if rec := send(h, admin, "DELETE", x.base+"/api/persons/7", ""); rec.Code != 204 || rec.Header().Get("Undo-Step") == "" {
			t.Errorf("delete: %d %s", rec.Code, rec.Body)
		}
		if rec := send(h, tim, "GET", "/api/setlists", ""); rec.Code != x.want {
			t.Errorf("account of the substitute after deleting in %q: %d", x.base, rec.Code)
		}
	}
	if rec := send(h, viewer, "GET", "/api/setlists", ""); rec.Code != 200 {
		t.Errorf("other account: %d", rec.Code)
	}
}
