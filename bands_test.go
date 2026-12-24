package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/server"
)

func TestFindAndOpenBands(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "bands")
	if got := findBands(dir); got != nil {
		t.Fatalf("no folder: %v", got)
	}
	for _, id := range []string{"second-band", "acoustic-duo", "Bad Name", defaultBandID} {
		d, err := db.Open(ctx, filepath.Join(dir, id, "setlist.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		if id == "second-band" {
			if _, err := d.Exec(`INSERT INTO app_setting(key, value) VALUES ('band.name', 'Second Band')`); err != nil {
				t.Fatal(err)
			}
		}
		d.Close()
	}
	os.MkdirAll(filepath.Join(dir, "ohne-datenbank"), 0o755)
	bands := findBands(dir)
	if len(bands) != 3 || bands[0].id != "acoustic-duo" || bands[1].id != defaultBandID || bands[2].id != "second-band" {
		t.Fatalf("bands: %+v", bands)
	}
	for i, want := range []string{"Acoustic Duo", "First Band", "Second Band"} {
		b, err := openBand(ctx, bands[i], musicFolder{}, server.DefaultSettings(), false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		if b.Name != want {
			t.Errorf("name %q, want %q", b.Name, want)
		}
	}

	broken := filepath.Join(dir, "kaputt", "setlist.sqlite")
	os.MkdirAll(filepath.Dir(broken), 0o755)
	os.WriteFile(broken, []byte("this is not a database, just some text that is long enough"), 0o644)
	if _, err := openBand(ctx, bandFiles{id: "kaputt", db: broken, setlists: t.TempDir()}, musicFolder{}, server.DefaultSettings(), false); err == nil {
		t.Error("a damaged database must give an error")
	}
}
