package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/setlist"
)

func newTestServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	store, err := setlist.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lyricsDir := t.TempDir()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p></w:body></w:document>`))
	zw.Close()
	os.WriteFile(filepath.Join(lyricsDir, "Song A, Band.docx"), buf.Bytes(), 0o644)

	ui := fstest.MapFS{
		"index.html": {Data: []byte("<html>app</html>")},
		"sw.js":      {Data: []byte("const VERSION = '__APP_VERSION__';")},
	}
	h, err := New(Config{Bands: []Band{{ID: "first-band", Store: store, Lyrics: NewLyrics(lyricsDir, nil), Settings: DefaultSettings()}}, UI: ui})
	if err != nil {
		t.Fatal(err)
	}
	return h, lyricsDir
}

func do(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func upload(t *testing.T, h http.Handler, name, content string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write([]byte(content))
	mw.Close()
	req := httptest.NewRequest("POST", "/api/setlists", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return do(h, req)
}

func TestUploadListGetLyricsDelete(t *testing.T) {
	h, _ := newTestServer(t)
	rec := upload(t, h, "Setliste - 26-12-20 - Ort.csv",
		"SongName;Singer;Tune;Guitar;Duration;Reserve;LyricsFileName\nSong A;Mia;C;E;0,002;;Song A, Band\nSong B;Nora;D;DD;0,002;;Song B, Band\n")
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	var sl setlist.Setlist
	json.Unmarshal(rec.Body.Bytes(), &sl)
	if sl.Name != "Setliste - 26-12-20 - Ort" || len(sl.Entries) != 2 {
		t.Fatalf("setlist: %+v", sl)
	}
	if len(sl.MissingLyrics) != 1 || sl.MissingLyrics[0] != "Song B, Band" {
		t.Errorf("missing lyrics: %v", sl.MissingLyrics)
	}

	rec = do(h, httptest.NewRequest("GET", "/api/setlists", nil))
	if !strings.Contains(rec.Body.String(), `"songCount":2`) {
		t.Errorf("list: %s", rec.Body)
	}

	rec = do(h, httptest.NewRequest("GET", "/api/lyrics/"+strings.ReplaceAll("Song A, Band", " ", "%20"), nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Hello") {
		t.Errorf("lyrics: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, httptest.NewRequest("GET", "/api/lyrics/..%2F..%2Fetc%2Fpasswd", nil)); rec.Code != 404 {
		t.Errorf("path traversal: %d", rec.Code)
	}

	if rec := do(h, httptest.NewRequest("DELETE", "/api/setlists/"+sl.ID, nil)); rec.Code != 204 {
		t.Errorf("delete: %d", rec.Code)
	}
	if rec := do(h, httptest.NewRequest("GET", "/api/setlists/"+sl.ID, nil)); rec.Code != 404 {
		t.Errorf("get after delete: %d", rec.Code)
	}
}

func TestUploadRejectsBadCSV(t *testing.T) {
	h, _ := newTestServer(t)
	if rec := upload(t, h, "x.csv", "foo;bar\n1;2\n"); rec.Code != 400 {
		t.Errorf("got %d", rec.Code)
	}
}

func TestServiceWorkerGetsVersion(t *testing.T) {
	h, _ := newTestServer(t)
	rec := do(h, httptest.NewRequest("GET", "/sw.js", nil))
	if strings.Contains(rec.Body.String(), "__APP_VERSION__") || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("sw.js: %s", rec.Body)
	}
}

func TestClientIPBehindProxy(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	if got := clientIP(req); got != "198.51.100.7" {
		t.Errorf("behind proxy: %s", got)
	}
	req.RemoteAddr = "203.0.113.9:5000" // public peer: header could be forged
	if got := clientIP(req); got != "203.0.113.9" {
		t.Errorf("public peer: %s", got)
	}
}

func TestCrossSiteWriteBlocked(t *testing.T) {
	h, _ := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/setlists", strings.NewReader("x"))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if rec := do(h, req); rec.Code != 403 {
		t.Errorf("cross-site POST: %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/api/setlists", strings.NewReader("x"))
	req.Host = "setlist.example.org"
	req.Header.Set("Origin", "https://evil.example")
	if rec := do(h, req); rec.Code != 403 {
		t.Errorf("foreign origin: %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/api/setlists", strings.NewReader("x"))
	req.Host = "setlist.example.org"
	req.Header.Set("Origin", "https://setlist.example.org")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if rec := do(h, req); rec.Code == 403 {
		t.Errorf("same-origin POST must pass")
	}
}
