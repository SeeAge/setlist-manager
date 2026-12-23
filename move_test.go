package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/db"
)

// dataFolder is a data folder as before the move; the first band is marked with mark.
type dataFolder struct {
	t    *testing.T
	root string
}

func (d dataFolder) path(p string) string { return filepath.Join(d.root, filepath.FromSlash(p)) }

func (d dataFolder) open(file string) *sql.DB {
	d.t.Helper()
	c, err := db.Open(context.Background(), d.path(file))
	if err != nil {
		d.t.Fatal(err)
	}
	return c
}

func (d dataFolder) create(file, mark string) {
	d.t.Helper()
	c := d.open(file)
	defer c.Close()
	if _, err := c.Exec(`INSERT INTO app_setting(key, value) VALUES ('mark', ?)`, mark); err != nil {
		d.t.Fatal(err)
	}
}

func (d dataFolder) mark(file string) (mark string) {
	d.t.Helper()
	c := d.open(file)
	defer c.Close()
	if err := c.QueryRow(`SELECT value FROM app_setting WHERE key = 'mark'`).Scan(&mark); err != nil {
		d.t.Fatalf("%s: %v", file, err)
	}
	return mark
}

func (d dataFolder) write(file, text string) {
	d.t.Helper()
	os.MkdirAll(filepath.Dir(d.path(file)), 0o755)
	if err := os.WriteFile(d.path(file), []byte(text), 0o644); err != nil {
		d.t.Fatal(err)
	}
}

func (d dataFolder) has(file string) bool {
	_, err := os.Stat(d.path(file))
	return err == nil
}

// start moves as at a server start and checks which files are used.
func (d dataFolder) start(wantDB, wantSetlists string) {
	d.t.Helper()
	old := oldPlace{db: d.path("setlist.sqlite"), setlists: d.path("setlists")}
	file, setlists, err := moveFirstBand(context.Background(), old, d.path("bands/first-band"), d.root)
	if err != nil {
		d.t.Fatal(err)
	}
	if file != d.path(wantDB) || setlists != d.path(wantSetlists) {
		d.t.Fatalf("used: %s, %s", file, setlists)
	}
}

const newDB, newSetlists = "bands/first-band/setlist.sqlite", "bands/first-band/setlists"

func TestMoveFirstBand(t *testing.T) {
	d := dataFolder{t, t.TempDir()}
	d.create("setlist.sqlite", "echt")
	d.create("bands/second-band/setlist.sqlite", "sl")
	d.write("users.sqlite", "konten")
	d.write("setlists/a.json", "{}")

	d.start(newDB, newSetlists)
	if d.has("setlist.sqlite") || d.has("setlists") || !d.has(newSetlists+"/a.json") {
		t.Fatal("not everything was moved")
	}
	if d.mark(newDB) != "echt" || d.mark("bands/second-band/setlist.sqlite") != "sl" || !d.has("users.sqlite") {
		t.Fatal("data changed")
	}
	d.start(newDB, newSetlists) // second start: nothing to do
	if d.mark(newDB) != "echt" {
		t.Fatal("data changed at the second start")
	}

	// An older version started in between creates an empty database at the old place.
	d.create("setlist.sqlite", "leer")
	d.start(newDB, newSetlists)
	if d.mark(newDB) != "echt" || d.mark("setlist.sqlite") != "leer" {
		t.Fatal("the moved database must stay in use")
	}
}

// A killed server leaves its last changes in the -wal file.
func TestMoveKeepsWriteAheadLog(t *testing.T) {
	src := dataFolder{t, t.TempDir()}
	src.create("setlist.sqlite", "alt")
	c := src.open("setlist.sqlite")
	defer c.Close()
	if _, err := c.Exec(`UPDATE app_setting SET value = 'zuletzt' WHERE key = 'mark'`); err != nil {
		t.Fatal(err)
	}
	d := dataFolder{t, t.TempDir()}
	for _, f := range []string{"setlist.sqlite", "setlist.sqlite-wal"} {
		b, err := os.ReadFile(src.path(f))
		if err != nil || len(b) == 0 {
			t.Fatalf("%s: %d bytes, %v", f, len(b), err)
		}
		d.write(f, string(b))
	}
	d.start(newDB, newSetlists)
	if got := d.mark(newDB); got != "zuletzt" {
		t.Fatalf("mark = %q", got)
	}
	if d.has("setlist.sqlite-wal") || d.has("setlist.sqlite-shm") {
		t.Fatal("log left at the old place")
	}
}

func TestMoveWaitsForOpenDatabase(t *testing.T) {
	d := dataFolder{t, t.TempDir()}
	d.create("setlist.sqlite", "echt")
	d.write("setlists/a.json", "{}")
	c := d.open("setlist.sqlite")
	d.start("setlist.sqlite", "setlists")
	if d.has(newDB) {
		t.Fatal("moved although open")
	}
	c.Close()
	d.start(newDB, newSetlists)
	if d.mark(newDB) != "echt" {
		t.Fatal("data changed")
	}
}

// The bands folder was copied from a computer that had already moved: the local database wins.
func TestMovePutsCopiedBandAside(t *testing.T) {
	d := dataFolder{t, t.TempDir()}
	d.create("setlist.sqlite", "synology")
	d.create(newDB, "pc")
	d.start(newDB, newSetlists)
	if got := d.mark(newDB); got != "synology" {
		t.Fatalf("mark = %q", got)
	}
	aside, _ := filepath.Glob(d.path("backup-first-band-*/setlist.sqlite"))
	if len(aside) != 1 {
		t.Fatalf("copy not kept: %v", aside)
	}
}

func TestNewInstallation(t *testing.T) {
	d := dataFolder{t, filepath.Join(t.TempDir(), "data")}
	d.start(newDB, newSetlists)
	d.create(newDB, "neu")
	d.create("setlist.sqlite", "ältere Version")
	d.start(newDB, newSetlists)
	if d.mark(newDB) != "neu" {
		t.Fatal("wrong database")
	}
}

func TestDataPlaces(t *testing.T) {
	for _, k := range []string{"SV_DB", "SV_BANDS_DIR", "SV_DATA_DIR"} {
		t.Setenv(k, "")
	}
	check := func(name, dataDir, bandsDir, oldDB, oldSetlists string) {
		t.Helper()
		d, b, old := dataPlaces()
		for i, p := range [][2]string{{d, dataDir}, {b, bandsDir}, {old.db, oldDB}, {old.setlists, oldSetlists}} {
			if p[0] != filepath.FromSlash(p[1]) {
				t.Errorf("%s, %d: %s, want %s", name, i, p[0], p[1])
			}
		}
	}
	check("default", "data", "data/bands", "data/setlist.sqlite", "data/setlists")
	t.Setenv("SV_BANDS_DIR", "/data/bands")
	check("Docker", "/data", "/data/bands", "/data/setlist.sqlite", "/data/setlists")
	t.Setenv("SV_BANDS_DIR", "")
	t.Setenv("SV_DB", filepath.FromSlash("data/setlist.sqlite"))
	check("start script on the PC", "data", "data/bands", "data/setlist.sqlite", "data/setlists")
	t.Setenv("SV_DB", "/data/setlist.sqlite")
	t.Setenv("SV_DATA_DIR", "/data/setlists")
	check("older Docker image", "/data", "/data/bands", "/data/setlist.sqlite", "/data/setlists")
}

// An installation from before the ID was neutral keeps the folder, the ID and the name of its first band.
func TestFirstBandFromNote(t *testing.T) {
	dir := t.TempDir()
	want := func(id, name string) {
		t.Helper()
		got, err := firstBandID(dir)
		if err != nil || got != id || nameFromID(got) != name {
			t.Fatalf("first band: %q, %q, %v", got, nameFromID(got), err)
		}
	}
	want("first-band", "First Band")
	for _, name := range []string{"loud-and-late-umgezogen.txt", "Not an ID-umgezogen.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want("loud-and-late", "Loud And Late")
	if err := os.WriteFile(filepath.Join(dir, "other-umgezogen.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := firstBandID(dir); err == nil {
		t.Fatal("two notes must stop the start")
	}
}
