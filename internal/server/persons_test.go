package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

func TestDeletePerson(t *testing.T) {
	h := loginHandler(t)
	admin := signIn(t, h, "band", "pw")
	for _, base := range []string{"", "/bands/second-band"} { // id 8
		if rec := send(h, admin, "POST", base+"/api/persons", `{"name":"Kim","active":true}`); rec.Code != 201 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	deletable := func(id int64) bool {
		t.Helper()
		var list []editor.PersonDetail
		if err := json.Unmarshal(send(h, admin, "GET", "/api/persons", "").Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			if p.ID == id {
				return p.Deletable
			}
		}
		return false
	}
	if !deletable(8) || deletable(1) {
		t.Fatal("only Kim is not in use")
	}
	for _, user := range []string{`{"login":"kim","active":true,"band":"first-band","personId":8,"password":"lang genug!"}`,
		`{"login":"viewer","active":true,"band":"first-band","password":"lang genug!"}`} {
		if rec := send(h, admin, "POST", "/api/users", user); rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	if rec := send(h, admin, "DELETE", "/api/persons/8", ""); deletable(8) || rec.Code != 400 || !strings.Contains(rec.Body.String(), "user account") {
		t.Errorf("person with a user account: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, signIn(t, h, "viewer", "lang genug!"), "DELETE", "/bands/second-band/api/persons/8", ""); rec.Code != 403 {
		t.Errorf("viewer: %d", rec.Code)
	}
	if rec := send(h, signIn(t, h, "viewer", "lang genug!"), "DELETE", "/api/persons/8", ""); rec.Code != 403 {
		t.Errorf("viewer: %d", rec.Code)
	}
	// The account belongs to the first band only.
	if rec := send(h, admin, "DELETE", "/bands/second-band/api/persons/8", ""); rec.Code != 204 || rec.Header().Get("Undo-Step") == "" {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, admin, "DELETE", "/api/persons/1", ""); rec.Code != 400 {
		t.Errorf("singer: %d", rec.Code)
	}
}
