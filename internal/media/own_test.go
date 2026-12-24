package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadedFiles(t *testing.T) {
	d, root := setup(t)
	own := filepath.Join(t.TempDir(), "audio") // made with the first upload
	lib := New(d, root, own)
	up := func(name, content, want string) {
		t.Helper()
		if got, err := lib.Upload(name, strings.NewReader(content)); err != nil || got != want {
			t.Fatalf("upload %q: %q %v, want %q", name, got, err, want)
		}
	}
	up("Fehlt - Niemand.MP3", "a", "app:/Fehlt - Niemand.mp3")
	up("fehlt - niemand.mp3", "a", "app:/Fehlt - Niemand.mp3")     // the same file again
	up("Fehlt - Niemand.mp3", "b", "app:/Fehlt - Niemand (2).mp3") // another one
	up("Fehlt - Niemand.wav", "c", "app:/Fehlt - Niemand (3).wav") // names are matched without extension
	up(`..\../x/.Who's "that"?.mp3`, "d", "app:/Who's _that__.mp3")
	up("con.mp3", "e", "app:/_con.mp3")
	for _, bad := range []string{"notes.txt", "", ".mp3", "../..", "...mp3"} {
		if got, err := lib.Upload(bad, strings.NewReader("x")); !errors.Is(err, ErrInvalid) {
			t.Errorf("upload %q: %q %v", bad, got, err)
		}
	}
	if _, err := lib.Upload("empty.mp3", strings.NewReader("")); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty file: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(own, ".upload-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}

	// A song that only has the name of a file gets the uploaded one; files of the MP3 folder come first.
	up("Angels - Robbie Williams.mp3", "f", "app:/Angels - Robbie Williams.mp3")
	rep, err := lib.Scan(context.Background())
	if err != nil || !rep.RootOK || rep.Linked != 4 || rep.Files != 10 {
		t.Fatalf("scan: %+v %v", rep, err)
	}
	if st, src := status(t, d, 102); st != "linked" || src != "app:/Fehlt - Niemand.mp3" {
		t.Fatalf("linked: %s %s", st, src)
	}
	if _, src := status(t, d, 100); src != "Angels - Robbie Williams.mp3" {
		t.Fatalf("MP3 folder first: %s", src)
	}
	a, err := lib.Open(context.Background(), 102)
	if err != nil || a.Name != "Fehlt - Niemand.mp3" {
		t.Fatalf("open: %+v %v", a, err)
	}
	a.Close()

	// Rename and delete, only uploaded files.
	if got, err := lib.Rename("app:/_con.mp3", "Neu/alt.mp3"); err != nil || got != "app:/Neu_alt.mp3" {
		t.Fatalf("rename: %q %v", got, err)
	}
	if got, err := lib.Rename("app:/Neu_alt.mp3", "neu_ALT"); err != nil || got != "app:/neu_ALT.mp3" {
		t.Fatalf("only upper/lower case: %q %v", got, err)
	}
	if _, err := lib.Rename("app:/neu_ALT.mp3", "fehlt - niemand"); !errors.Is(err, ErrExists) {
		t.Fatalf("name taken: %v", err)
	}
	if _, err := lib.Rename("Angels - Robbie Williams.mp3", "x"); !errors.Is(err, ErrNotOwn) {
		t.Fatalf("file of the MP3 folder: %v", err)
	}
	if err := lib.Delete("Angels - Robbie Williams.mp3"); !errors.Is(err, ErrNotOwn) {
		t.Fatalf("file of the MP3 folder: %v", err)
	}
	for _, f := range []string{"app:/../db.sqlite", "app:/../x.mp3", `app:/..\x.mp3`, "app:/", "app:/gone.mp3"} {
		if err := lib.Delete(f); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete %q: %v", f, err)
		}
	}
	if err := lib.Delete("app:/Angels - Robbie Williams.mp3"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Angels - Robbie Williams.mp3")); err != nil {
		t.Fatal(err)
	}
}

// If the MP3 folder is away for a while, its links stay and uploaded files go on working.
func TestUploadedWithoutFolder(t *testing.T) {
	ctx := context.Background()
	d, root := setup(t)
	own := t.TempDir()
	lib := New(d, root, own)
	lib.Scan(ctx)
	if err := os.Rename(root, root+"-away"); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Upload("Fehlt - Niemand.mp3", strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	rep, err := lib.Scan(ctx)
	if err == nil || rep.RootOK || rep.Lost != 0 {
		t.Fatalf("folder away: %+v %v", rep, err)
	}
	if st, _ := status(t, d, 100); st != "linked" {
		t.Fatalf("link lost: %s", st)
	}
	if st, _ := status(t, d, 102); st != "linked" {
		t.Fatalf("uploaded file: %s", st)
	}
	if files, err := lib.Files(); err != nil || len(files) != 1 {
		t.Fatalf("files: %v %v", files, err)
	}
	// An installation without an MP3 folder is fine.
	d.Exec(`UPDATE media_file SET source_path = NULL, status = 'missing' WHERE id <> 102`)
	if rep, err := lib.Scan(ctx); err != nil || !rep.RootOK {
		t.Fatalf("no folder: %+v %v", rep, err)
	}
}
