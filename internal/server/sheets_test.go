package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func uploadFile(t *testing.T, srv *httptest.Server, user, pw, path, name string, data []byte) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	req, _ := http.NewRequest("POST", srv.URL+path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(signIn(t, srv.Config.Handler, user, pw))
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	raw, _ := io.ReadAll(res.Body)
	json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func simpleDocx(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	io.WriteString(w, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>`+text+`</w:t></w:r></w:p></w:body></w:document>`)
	zw.Close()
	return buf.Bytes()
}

func TestSheetsAPI(t *testing.T) {
	srv := newEditorServer(t)
	doc := simpleDocx(t, "Klavier")

	if status, _ := uploadFile(t, srv, "buehne", "view", "/api/sheets/import", "Angels, Robbie Williams.docx", doc); status != 403 {
		t.Errorf("viewer import: want 403, got %d", status)
	}
	if status, _ := uploadFile(t, srv, "band", "pw", "/api/sheets/import", "kaputt.docx", []byte("x")); status != 400 {
		t.Errorf("broken file: want 400, got %d", status)
	}
	status, r := uploadFile(t, srv, "band", "pw", "/api/sheets/import", "Robbie Williams - Angels.docx", doc)
	if status != 200 || r["existing"] != false {
		t.Fatalf("import: %d %v", status, r)
	}
	id := toJSON(r["id"])
	if _, again := uploadFile(t, srv, "band", "pw", "/api/sheets/import", "robbie williams - angels.DOCX", doc); again["existing"] != true {
		t.Errorf("second import must not overwrite: %v", again)
	}
	if status, got := call(t, srv, "band", "pw", "POST", "/api/sheets/link", `{"ids":[`+id+`]}`); status != 200 || got["linked"] == float64(0) {
		t.Errorf("link: %d %v", status, got)
	}
	if _, got := call(t, srv, "buehne", "view", "GET", "/api/sheets/"+id, ""); !strings.Contains(toJSON(got["songs"]), `"Angels"`) || !strings.Contains(toJSON(got["songs"]), `"Angels (L)"`) {
		t.Errorf("not linked to the arrangements: %v", got["songs"])
	}
	if _, rep := call(t, srv, "buehne", "view", "GET", "/api/repertoire", ""); !strings.Contains(toJSON(rep), `"sheets":[{"id":`+id) {
		t.Error("repertoire has no sheets")
	}

	// Images: stored by hash, inside the HTML for the stage; voices become colors, other images are dropped.
	png := []byte("\x89PNG\r\n\x1a\n0000")
	if status, _ := uploadFile(t, srv, "band", "pw", "/api/sheet-images", "x.svg", []byte("<svg onload=alert(1)>")); status != 400 {
		t.Errorf("svg: want 400, got %d", status)
	}
	_, img := uploadFile(t, srv, "band", "pw", "/api/sheet-images", "x.png", png)
	hash, _ := img["hash"].(string)
	body := toJSON(map[string]any{"title": "Angels", "mode": "portrait", "revision": 1,
		"html": `<p><img data-img="` + hash + `" data-w="200" src="x" onerror="alert(1)"><img src="y"><span data-voice="2">Pad</span></p>`})
	status, saved := call(t, srv, "band", "pw", "PUT", "/api/sheets/"+id, body)
	if want := `<p><img data-img="` + hash + `" data-w="200"><span data-color="#00ffff">Pad</span></p>`; status != 200 || saved["html"] != want || saved["mode"] != "portrait" {
		t.Errorf("save: %d %v", status, saved)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/sheets/"+id, body); status != 409 {
		t.Errorf("stale update: want 409, got %d", status)
	}
	// The key: readable ones are stored, a request without key (older page) keeps it.
	withKey := func(revision, key string) (int, map[string]any) {
		return call(t, srv, "band", "pw", "PUT", "/api/sheets/"+id, `{"title":"Angels","html":"<p><img data-img=\"`+hash+`\" data-w=\"200\"></p>","revision":`+revision+key+`}`)
	}
	if status, got := withKey("2", `,"key":"Gm"`); status != 200 || got["key"] != "Gm" {
		t.Errorf("key: %d %v", status, got)
	}
	if status, got := withKey("3", ""); status != 200 || got["key"] != "Gm" {
		t.Errorf("key lost: %d %v", status, got)
	}
	if status, _ := withKey("4", `,"key":"xy"`); status != 400 {
		t.Errorf("unreadable key: want 400, got %d", status)
	}
	if _, stage := call(t, srv, "buehne", "view", "GET", "/api/sheets/"+id+"/stage", ""); !strings.Contains(stage["html"].(string), `src="data:image/png;base64,`) {
		t.Errorf("stage: %v", stage)
	}
	// The background: per sheet and for all, without touching the revision; saving the text keeps it.
	white := func(id string) any {
		t.Helper()
		_, got := call(t, srv, "buehne", "view", "GET", "/api/sheets/"+id, "")
		return got["white"]
	}
	_, second := call(t, srv, "band", "pw", "POST", "/api/sheets", `{"title":"Second","html":"<p>x</p>"}`)
	other := toJSON(second["id"])
	for _, path := range []string{"/api/sheets/" + id + "/white", "/api/sheets/white"} {
		if status, _ := call(t, srv, "buehne", "view", "PUT", path, `{"white":true}`); status != 403 {
			t.Errorf("viewer %s: want 403, got %d", path, status)
		}
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/sheets/"+id+"/white", `{"white":true}`); status != 204 || white(id) != true || white(other) != false {
		t.Errorf("one sheet white: %d %v %v", status, white(id), white(other))
	}
	if status, got := withKey("4", ""); status != 200 || got["white"] != true {
		t.Errorf("background after saving: %d %v", status, got)
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/sheets/white", `{"white":true}`); status != 204 || white(id) != true || white(other) != true {
		t.Errorf("all white: %d %v %v", status, white(id), white(other))
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/sheets/white", `{"white":false}`); status != 204 || white(id) != false || white(other) != false {
		t.Errorf("all black: %d %v %v", status, white(id), white(other))
	}
	if status, _ := call(t, srv, "band", "pw", "PUT", "/api/sheets/999/white", `{"white":true}`); status != 404 {
		t.Errorf("unknown sheet: want 404, got %d", status)
	}
	if status, _ := call(t, srv, "band", "pw", "DELETE", "/api/sheets/"+id, ""); status != 204 {
		t.Errorf("delete: %d", status)
	}
	if _, rep := call(t, srv, "buehne", "view", "GET", "/api/repertoire", ""); strings.Contains(toJSON(rep), `"sheets":[{"id":`+id) {
		t.Error("link stays after delete")
	}
}
