package media

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
)

func write(t *testing.T, content string, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func takeOver(t *testing.T, l *Library, music string) ImportState {
	t.Helper()
	if err := l.StartImport(music); err != nil {
		t.Fatal(err)
	}
	l.importing.worker.Wait()
	s := l.ImportState()
	if s.Running {
		t.Fatal("still running")
	}
	return s
}

func content(t *testing.T, l *Library, id int64) string {
	t.Helper()
	a, err := l.Open(context.Background(), id)
	if err != nil {
		t.Fatalf("%d: %v", id, err)
	}
	defer a.Close()
	b, _ := io.ReadAll(a)
	return string(b)
}

func folderOf(t *testing.T, d *sql.DB) string {
	t.Helper()
	folder, chosen, err := db.MediaFolder(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if !chosen {
		return "?"
	}
	return folder
}

func TestImport(t *testing.T) {
	ctx := t.Context()
	d, root := setup(t)
	music, own := filepath.Dir(root), filepath.Join(t.TempDir(), "audio")
	// 102 lies in the folder of another band; the older copy closer to the root is a different file.
	write(t, "other", music, "Fehlt - Niemand.mp3")
	real := write(t, "ID3 moved", music, "Other Band", "Songs", "Fehlt - Niemand.mp3")
	when := time.Date(2020, 5, 1, 12, 0, 0, 0, time.UTC)
	os.Chtimes(real, when, when)
	st, _ := os.Stat(real)
	d.Exec(`UPDATE media_file SET source_path = 'Sub/Fehlt - Niemand.mp3', status = 'linked', etag = ? WHERE id = 102`, version(&file{size: st.Size(), mod: when}))
	// Uploaded before: the same file as one in the folder, and a different one with the same name.
	write(t, "ID3 Angels - Robbie Williams.mp3", own, "Angels - Robbie Williams.mp3")
	write(t, "different", own, "XMAS Songs", "hallelujah - pentatonix -1ht.mp3")
	d.Exec(`INSERT INTO media_file(id, kind, legacy_ref) VALUES (110, 'audio', 'app:/Angels - Robbie Williams.mp3')`)
	d.Exec(`UPDATE arrangement SET audio_file_id = 110 WHERE id = 5`)

	l := New(d, root, own)
	defer l.Close()
	if _, err := l.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := l.Open(ctx, 103)
	before := a.Version
	a.Close()

	s := takeOver(t, l, music)
	if s.Error != nil || !s.Done || s.Files != 5 || s.Copied != 5 || len(s.Missing) != 0 || len(s.Found) != 1 || s.Found[0] != "Other Band/Songs/Fehlt - Niemand.mp3" {
		t.Fatalf("%+v %v", s, s.Error)
	}
	if l.Root() != "" || folderOf(t, d) != "" {
		t.Fatal("the band still has an MP3 folder")
	}
	for id, want := range map[int64][2]string{
		101: {"app:/XMAS Songs/Hallelujah - Pentatonix -1HT (2).mp3", "ID3 XMAS Songs/Hallelujah - Pentatonix -1HT.mp3"},
		102: {"app:/Sub/Fehlt - Niemand.mp3", "ID3 moved"},
		103: {"app:/Lite/Black Velvet - Alannah Myles.MP3", "ID3 Lite/Black Velvet - Alannah Myles.MP3"},
		110: {"app:/Angels - Robbie Williams.mp3", "ID3 Angels - Robbie Williams.mp3"},
	} {
		if st, src := status(t, d, id); st != "linked" || src != want[0] {
			t.Errorf("%d: %s %q, want %q", id, st, src, want[0])
		} else if got := content(t, l, id); got != want[1] {
			t.Errorf("%d: %q, want %q", id, got, want[1])
		}
	}
	var one, five int64
	d.QueryRow(`SELECT (SELECT audio_file_id FROM arrangement WHERE id = 1), (SELECT audio_file_id FROM arrangement WHERE id = 5)`).Scan(&one, &five)
	if one != 110 || five != 110 {
		t.Errorf("the same file has two entries: %d %d", one, five)
	}
	// Copies saved offline on devices stay valid.
	a, err := l.Open(ctx, 103)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	if a.Version != before {
		t.Errorf("version %q, was %q", a.Version, before)
	}
	// The MP3 folder is untouched, nothing is left over.
	if files, err := walk(root); err != nil || len(files) != 4 {
		t.Errorf("MP3 folder: %v %v", files, err)
	}
	if _, err := os.Stat(filepath.Join(own, importFolder)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("leftovers: %v", err)
	}

	// Files in subfolders can be renamed and deleted like uploaded ones.
	to, err := l.Rename("app:/Lite/Black Velvet - Alannah Myles.MP3", "Velvet")
	if err != nil || to != "app:/Lite/Velvet.MP3" {
		t.Fatalf("%q %v", to, err)
	}
	if err := l.Delete(to); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"app:/../x.mp3", "app:/.import/x.mp3", "app:/Lite/../../x.mp3", `app:/Lite\x.mp3`} {
		if err := l.Delete(bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if err := l.StartImport(music); err == nil {
		t.Error("there is no folder to take over any more")
	}
}

func TestImportChangesNothingWhenItFails(t *testing.T) {
	d, root := setup(t)
	own := filepath.Join(t.TempDir(), "audio")
	l := New(d, root, own)
	defer l.Close()
	db.SetMediaFolder(t.Context(), d, "x")

	// The copies cannot be written.
	blocker := write(t, "in the way", own, importFolder)
	st := takeOver(t, l, "")
	if st.Error == nil || st.Done {
		t.Errorf("%+v", st)
	}
	if _, src := status(t, d, 100); src != "Angels - Robbie Williams.mp3" || l.Root() != root || folderOf(t, d) != "x" {
		t.Errorf("changed: %q %q", src, l.Root())
	}
	if _, err := os.Stat(blocker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("leftovers: %v", err)
	}
	// Nothing is in the way any more. Copies left by a takeover that was stopped are used.
	if st = takeOver(t, l, ""); st.Error != nil || !st.Done || len(st.Missing) != 1 {
		t.Errorf("%+v %v", st, st.Error)
	}
}

func TestCopyFile(t *testing.T) {
	dir, own := t.TempDir(), t.TempDir()
	p := write(t, "one", dir, "Sub", "a.mp3")
	info, _ := os.Stat(p)
	from, _ := os.OpenRoot(dir)
	defer from.Close()
	to, _ := os.OpenRoot(own)
	defer to.Close()
	job := copyJob{file: file{rel: "Sub/a.mp3", size: 3, mod: info.ModTime()}, from: from}
	if err := copyFile(t.Context(), to, job); err != nil {
		t.Fatal(err)
	}
	// A second time the copy is used, the file is not read again.
	os.Remove(p)
	if err := copyFile(t.Context(), to, job); err != nil {
		t.Fatal(err)
	}
	var unread *readError
	job.rel = "Sub/b.mp3"
	if err := copyFile(t.Context(), to, job); !errors.As(err, &unread) {
		t.Fatalf("missing file: %v", err)
	}
	write(t, "longer than before", dir, "Sub", "b.mp3")
	if err := copyFile(t.Context(), to, job); !errors.As(err, &unread) {
		t.Fatalf("changed file: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	job.size = int64(len("longer than before"))
	if err := copyFile(ctx, to, job); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped: %v", err)
	}
}

func TestImportFromEmptyOrMissingFolder(t *testing.T) {
	d, _ := setup(t)
	for _, root := range []string{t.TempDir(), filepath.Join(t.TempDir(), "gone")} {
		l := New(d, root, filepath.Join(t.TempDir(), "audio"))
		if s := takeOver(t, l, ""); s.Error == nil || s.Done || l.Root() == "" {
			t.Errorf("%s: %+v", root, s)
		}
		l.Close()
	}
}
