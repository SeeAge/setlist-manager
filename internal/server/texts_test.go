package server

import (
	"net/url"
	"strings"
	"testing"
)

func TestTextsAPI(t *testing.T) {
	srv := newEditorServer(t)
	status, created := call(t, srv, "band", "pw", "POST", "/api/texts",
		`{"title":"Angels, Robbie Williams","html":"<p><span data-voice=\"2\">I sit and wait</span><img src=x onerror=alert(1)></p>"}`)
	if status != 201 {
		t.Fatalf("create: %d %v", status, created)
	}
	if created["html"] != `<p><span data-voice="2">I sit and wait</span></p>` {
		t.Errorf("not sanitized: %v", created["html"])
	}
	id := toJSON(created["id"])

	if status, _ := call(t, srv, "buehne", "view", "POST", "/api/texts", `{"title":"x","html":""}`); status != 403 {
		t.Errorf("viewer create: want 403, got %d", status)
	}
	if status, _ := call(t, srv, "buehne", "view", "GET", "/api/texts/"+id, ""); status != 200 {
		t.Errorf("viewer read: %d", status)
	}

	// The repertoire finds the text by the old DOCX name before it is linked (editor and Songbase link to it).
	if status, rep := call(t, srv, "buehne", "view", "GET", "/api/repertoire", ""); status != 200 ||
		!strings.Contains(toJSON(rep), `"lyricsId":`+id) {
		t.Errorf("repertoire lyricsId: %d", status)
	}

	// Link to the demo arrangements 1 and 2 ("Angels", "Angels (L)").
	if status, got := call(t, srv, "band", "pw", "PUT", "/api/texts/"+id+"/songs", `{"arrangements":[1,2]}`); status != 200 || !strings.Contains(toJSON(got), "Angels (L)") {
		t.Errorf("songs: %d %v", status, got)
	}

	// The stage view finds the text by title.
	status, doc := call(t, srv, "buehne", "view", "GET", "/api/lyrics/"+url.PathEscape("Angels, Robbie Williams"), "")
	if status != 200 || !strings.Contains(toJSON(doc), "I sit and wait") {
		t.Errorf("stage lyrics: %d %v", status, doc)
	}

	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/texts/"+id, `{"title":"Angels, Robbie Williams","html":"<p>v2</p>","revision":1}`); status != 200 {
		t.Errorf("update: %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/texts/"+id, `{"title":"Angels, Robbie Williams","html":"<p>old</p>","revision":1}`); status != 409 {
		t.Errorf("stale update: want 409, got %d", status)
	}
	if status, got := call(t, srv, "band", "pw", "GET", "/api/texts/"+id, ""); status != 200 || toJSON(got["revision"]) != "2" {
		t.Errorf("get: %d %v", status, got)
	}
	if status, got := call(t, srv, "buehne", "view", "GET", "/api/settings", ""); status != 200 ||
		!strings.Contains(toJSON(got), `"key":"duet"`) || !strings.Contains(toJSON(got), `{"color":"#ff0000","match":"Mia"}`) {
		t.Errorf("settings: %d %v", status, toJSON(got))
	}
	if status, _ := call(t, srv, "buehne", "view", "PUT", "/api/colors", `{"voices":[]}`); status != 403 {
		t.Errorf("viewer colors: want 403, got %d", status)
	}
	if status, got := call(t, srv, "band", "pw", "PUT", "/api/colors", `{"voices":[{"key":"cue","label":"Ansagen","color":"#FFEE00","button":true}]}`); status != 200 ||
		!strings.Contains(toJSON(got), `"label":"Ansagen"`) {
		t.Errorf("colors: %d %v", status, toJSON(got))
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/colors", `{"voices":[{"key":"cue","label":"x","color":"gelb"}]}`); status != 400 {
		t.Errorf("bad color: want 400, got %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "POST", "/api/texts/import", ""); status != 200 {
		t.Errorf("import: %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "DELETE", "/api/texts/"+id, ""); status != 204 {
		t.Errorf("delete: %d", status)
	}
}
