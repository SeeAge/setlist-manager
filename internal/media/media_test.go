package media

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/db"
)

func setup(t *testing.T) (*sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := db.LoadDemo(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO media_file(id, kind, legacy_ref) VALUES (100, 'audio', 'Angels - Robbie Williams')`,
		`INSERT INTO media_file(id, kind, legacy_ref) VALUES (101, 'audio', 'XMAS Songs/Hallelujah - Pentatonix -1HT')`,
		`INSERT INTO media_file(id, kind, legacy_ref) VALUES (102, 'audio', 'Fehlt - Niemand')`,
		`INSERT INTO media_file(id, kind, legacy_ref) VALUES (103, 'audio', 'Lite/Black Velvet - Alannah Myles.mp3')`,
		`UPDATE arrangement SET audio_file_id = 100 WHERE id = 1`,
		`UPDATE arrangement SET audio_file_id = 101 WHERE id = 2`,
		`UPDATE arrangement SET audio_file_id = 102 WHERE id = 3`,
		`UPDATE arrangement SET audio_file_id = 103 WHERE id = 4`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	root := t.TempDir()
	for _, f := range []string{
		"Angels - Robbie Williams.mp3",
		"Lite/Angels - Robbie Williams.mp3", // same name deeper: the root one wins
		"Lite/Black Velvet - Alannah Myles.MP3",
		"XMAS Songs/Hallelujah - Pentatonix -1HT.mp3",
		".hidden/Fehlt - Niemand.mp3", // hidden folders are skipped
		"notes.txt",
	} {
		p := filepath.Join(root, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("ID3 "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d, root
}

func status(t *testing.T, d *sql.DB, id int64) (st, src string) {
	t.Helper()
	if err := d.QueryRow(`SELECT status, COALESCE(source_path, '') FROM media_file WHERE id = ?`, id).Scan(&st, &src); err != nil {
		t.Fatal(err)
	}
	return
}

func TestScanLinksByPathAndName(t *testing.T) {
	d, root := setup(t)
	lib := New(d, root, "")
	rep, err := lib.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Files != 4 || rep.Linked != 3 || rep.NewlyFound != 3 {
		t.Fatalf("report %+v", rep)
	}
	if len(rep.Missing) != 1 || rep.Missing[0] != "Fehlt - Niemand" {
		t.Fatalf("missing %v", rep.Missing)
	}
	for id, want := range map[int64]string{
		100: "Angels - Robbie Williams.mp3",
		101: "XMAS Songs/Hallelujah - Pentatonix -1HT.mp3",
		103: "Lite/Black Velvet - Alannah Myles.MP3",
	} {
		if st, src := status(t, d, id); st != "linked" || src != want {
			t.Errorf("%d: %s %q, want %q", id, st, src, want)
		}
	}
	// Second scan: nothing new.
	if rep, _ = lib.Scan(context.Background()); rep.NewlyFound != 0 || rep.Linked != 3 {
		t.Fatalf("second scan %+v", rep)
	}

	// File removed from the Nextcloud: missing again.
	os.Remove(filepath.Join(root, "XMAS Songs", "Hallelujah - Pentatonix -1HT.mp3"))
	if rep, _ = lib.Scan(context.Background()); rep.Lost != 1 || rep.Linked != 2 {
		t.Fatalf("after remove %+v", rep)
	}
	if st, _ := status(t, d, 101); st != "missing" {
		t.Fatal("101 should be missing")
	}
}

func TestOpenStaysInRoot(t *testing.T) {
	d, root := setup(t)
	lib := New(d, root, "")
	if _, err := lib.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, err := lib.Open(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(a)
	a.Close()
	if string(data) != "ID3 Angels - Robbie Williams.mp3" || a.Mime != "audio/mpeg" {
		t.Fatalf("%q %s", data, a.Mime)
	}
	if _, err := lib.Open(context.Background(), 102); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unlinked: %v", err)
	}
	secret := filepath.Join(filepath.Dir(root), "secret.mp3")
	os.WriteFile(secret, []byte("x"), 0o644)
	t.Cleanup(func() { os.Remove(secret) })
	d.Exec(`UPDATE media_file SET status = 'linked', source_path = '../secret.mp3' WHERE id = 102`)
	if _, err := lib.Open(context.Background(), 102); !errors.Is(err, ErrNotFound) {
		t.Fatalf("path outside the root must not open: %v", err)
	}
}

func TestDuplicateEntriesMerge(t *testing.T) {
	d, root := setup(t)
	// The song form created a second entry for the same file.
	d.Exec(`INSERT INTO media_file(id, kind, legacy_ref) VALUES (104, 'audio', 'Angels - Robbie Williams.mp3')`)
	d.Exec(`UPDATE arrangement SET audio_file_id = 104 WHERE id = 3`)
	if _, err := New(d, root, "").Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	var id int64
	d.QueryRow(`SELECT audio_file_id FROM arrangement WHERE id = 3`).Scan(&id)
	if id != 100 {
		t.Fatalf("arrangement 3 -> %d, want 100", id)
	}
}

func TestMissingRoot(t *testing.T) {
	d, _ := setup(t)
	rep, err := New(d, filepath.Join(t.TempDir(), "nope"), "").Scan(context.Background())
	if err == nil || rep.RootOK {
		t.Fatal("missing root must fail")
	}
}

func TestIsFile(t *testing.T) {
	for mode, want := range map[fs.FileMode]bool{
		0: true, 0o644: true, fs.ModeIrregular: true, // online-only file of the Nextcloud client on Windows
		fs.ModeDir: false, fs.ModeSymlink: false, fs.ModeNamedPipe: false,
	} {
		if got := isFile(mode); got != want {
			t.Errorf("isFile(%v) = %v", mode, got)
		}
	}
}
