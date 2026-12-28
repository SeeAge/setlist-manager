package server

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

// binaryManifest builds <manifest package="0.x" versionCode=code versionName=name> as Android's build tools do.
func binaryManifest(code uint32, name string, utf8 bool) []byte {
	le := binary.LittleEndian
	chunk := func(kind uint16, header, body []byte) []byte {
		b := le.AppendUint16(nil, kind)
		b = le.AppendUint16(b, uint16(8+len(header)))
		b = le.AppendUint32(b, uint32(8+len(header)+len(body)))
		return append(append(b, header...), body...)
	}
	words := func(values ...uint32) (b []byte) {
		for _, v := range values {
			b = le.AppendUint32(b, v)
		}
		return b
	}
	list := []string{"versionCode", "versionName", "package", name}
	var offsets, data []byte
	for _, s := range list {
		offsets = le.AppendUint32(offsets, uint32(len(data)))
		units := utf16.Encode([]rune(s))
		if utf8 {
			data = append(append(append(data, byte(len(units)), byte(len(s))), s...), 0)
			continue
		}
		data = le.AppendUint16(data, uint16(len(units)))
		for _, u := range append(units, 0) {
			data = le.AppendUint16(data, u)
		}
	}
	flags := uint32(0)
	if utf8 {
		flags = 1 << 8
	}
	const none = 0xffffffff
	attr := func(key, raw uint32, kind byte, value uint32) []byte {
		return append(words(none, key, raw), append([]byte{8, 0, 0, kind}, words(value)...)...)
	}
	element := words(none, 2)
	for _, v := range []uint16{20, 20, 3, 0, 0, 0} {
		element = le.AppendUint16(element, v)
	}
	element = append(element, attr(2, 3, 3, 3)...)
	element = append(element, attr(0, none, 0x10, code)...)
	element = append(element, attr(1, 3, 3, 3)...)
	body := chunk(0x0001, words(uint32(len(list)), 0, flags, uint32(28+len(offsets)), 0), append(offsets, data...))
	body = append(body, chunk(0x0180, nil, words(0x0101021b, 0x0101021c))...)
	body = append(body, chunk(0x0102, words(1, none), element)...)
	return chunk(0x0003, nil, body)
}

func TestManifestVersion(t *testing.T) {
	for _, utf8 := range []bool{true, false} {
		b := binaryManifest(10400, "1.4.0-ä", utf8)
		if code, name, err := manifestVersion(b); code != 10400 || name != "1.4.0-ä" || err != nil {
			t.Errorf("utf8 %v: %d %q %v", utf8, code, name, err)
		}
		for n := range b { // damaged files must not stop the server
			manifestVersion(b[:n])
			broken := bytes.Clone(b)
			broken[n] = 0xff
			manifestVersion(broken)
		}
	}
	if _, _, err := manifestVersion([]byte("<manifest/>")); err == nil {
		t.Error("text accepted")
	}
}

func zipWith(t *testing.T, name string, content ...byte) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, err := z.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(content); err != nil {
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

	apk := zipWith(t, "AndroidManifest.xml", binaryManifest(10400, "1.4.0", true)...)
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
	if rec := send(h, viewer, "GET", info, ""); !strings.Contains(rec.Body.String(), `"versionCode":10400,"version":"1.4.0"`) {
		t.Errorf("version: %s", rec.Body)
	}
	rec := send(h, viewer, "GET", file, "")
	if rec.Code != 200 || rec.Body.String() != apk || rec.Header().Get("Content-Type") != "application/vnd.android.package-archive" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("download: %d %v, %d bytes", rec.Code, rec.Header(), rec.Body.Len())
	}
	// Without a readable version the download still works.
	if rec := send(h, admin, "PUT", info, zipWith(t, "AndroidManifest.xml")); rec.Code != 204 {
		t.Errorf("no version: %d", rec.Code)
	}
	if rec := send(h, viewer, "GET", info, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"versionCode":0`) {
		t.Errorf("no version: %d %s", rec.Code, rec.Body)
	}
}
