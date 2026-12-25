package server

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func zipWith(t *testing.T, name string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	if _, err := z.Create(name); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestAndroidApp(t *testing.T) {
	h := loginHandler(t)
	admin, viewer := signIn(t, h, "band", "pw"), signIn(t, h, "buehne", "view")
	const info, file = "/api/android-app", "/api/android-app/setlist-manager.apk"

	if rec := send(h, nil, "GET", file, ""); rec.Code != 401 {
		t.Errorf("without login: %d", rec.Code)
	}
	if rec := send(h, viewer, "GET", info, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"size":0`) {
		t.Errorf("no file yet: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, viewer, "GET", file, ""); rec.Code != 404 {
		t.Errorf("no file yet: %d", rec.Code)
	}

	apk := zipWith(t, "AndroidManifest.xml")
	if rec := send(h, viewer, "PUT", info, apk); rec.Code != 403 {
		t.Errorf("upload by a viewer: %d", rec.Code)
	}
	if rec := send(h, admin, "PUT", info, apk); rec.Code != 204 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	for _, bad := range []string{"", "no zip", zipWith(t, "song.txt")} { // the good file stays
		if rec := send(h, admin, "PUT", info, bad); rec.Code != 400 {
			t.Errorf("upload of something else: %d", rec.Code)
		}
	}
	rec := send(h, viewer, "GET", file, "")
	if rec.Code != 200 || rec.Body.String() != apk || rec.Header().Get("Content-Type") != "application/vnd.android.package-archive" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("download: %d %v, %d bytes", rec.Code, rec.Header(), rec.Body.Len())
	}
}
