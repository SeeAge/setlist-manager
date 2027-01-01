package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

func TestPracticeMarks(t *testing.T) {
	h := loginHandler(t)
	admin, viewer := signIn(t, h, "band", "pw"), signIn(t, h, "buehne", "view")
	const path = "/api/practice/marks"

	// Everybody may keep passages, also who may only view.
	rec := send(h, viewer, "POST", path, `{"songId":3,"name":" Refrain ","startMs":61000,"endMs":75500}`)
	var m editor.PracticeMark
	json.Unmarshal(rec.Body.Bytes(), &m)
	if rec.Code != 201 || m.ID == 0 || m.Name != "Refrain" {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	one := fmt.Sprintf("%s/%d", path, m.ID)
	if rec := send(h, viewer, "PUT", one, `{"name":"Refrain 2","startMs":62000,"endMs":75500}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"songId":3`) {
		t.Errorf("change: %d %s", rec.Code, rec.Body)
	}
	if body := send(h, viewer, "GET", path, "").Body.String(); !strings.Contains(body, `"name":"Refrain 2","startMs":62000,"endMs":75500`) {
		t.Errorf("list: %s", body)
	}

	// They are nobody else's, not even an administrator's.
	if body := send(h, admin, "GET", path, "").Body.String(); strings.TrimSpace(body) != "[]" {
		t.Errorf("list of somebody else: %s", body)
	}
	for method, body := range map[string]string{"PUT": `{"name":"x","startMs":0,"endMs":5000}`, "DELETE": ""} {
		if rec := send(h, admin, method, one, body); rec.Code != 404 {
			t.Errorf("%s by somebody else: %d", method, rec.Code)
		}
	}
	for body, want := range map[string]int{
		`{"songId":3,"name":"","startMs":0,"endMs":5000}`:      400,
		`{"songId":3,"name":"x","startMs":5000,"endMs":5000}`:  400,
		`{"songId":3,"name":"x","startMs":-1,"endMs":5000}`:    400,
		`{"songId":9999,"name":"x","startMs":0,"endMs":5000}`:  404,
		`{"songId":3,"name":"x","startMs":0,"endMs":99999999}`: 400,
	} {
		if rec := send(h, viewer, "POST", path, body); rec.Code != want {
			t.Errorf("%s: %d, want %d", body, rec.Code, want)
		}
	}
	if rec := send(h, viewer, "DELETE", one, ""); rec.Code != 204 {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}

	// Substitutes have their own as well; they go with the account.
	send(h, admin, "POST", "/api/users", `{"login":"tim","active":true,"bands":["first-band"],"personId":7,"password":"lang genug!"}`)
	tim := signIn(t, h, "tim", "lang genug!")
	if rec := send(h, tim, "POST", path, `{"songId":3,"name":"Solo","startMs":0,"endMs":5000}`); rec.Code != 201 {
		t.Fatalf("substitute: %d %s", rec.Code, rec.Body)
	}
	var users struct {
		Users []struct {
			ID    int64
			Login string
		}
	}
	json.Unmarshal(send(h, admin, "GET", "/api/users", "").Body.Bytes(), &users)
	for _, u := range users.Users {
		if u.Login == "tim" {
			send(h, admin, "DELETE", fmt.Sprintf("/api/users/%d", u.ID), "")
		}
	}
	send(h, admin, "POST", "/api/users", `{"login":"tom","active":true,"bands":["first-band"],"password":"lang genug!"}`)
	if body := send(h, signIn(t, h, "tom", "lang genug!"), "GET", path, "").Body.String(); strings.TrimSpace(body) != "[]" {
		t.Errorf("a new user got the passages of a deleted one: %s", body)
	}
}
