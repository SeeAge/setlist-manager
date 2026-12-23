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
	if got := findBands(dir, defaultBandID); got != nil {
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
	t.Setenv("SV_MEDIA_DIR_SECOND_BAND", "/mp3/sl")

	bands := findBands(dir, defaultBandID)
	if len(bands) != 2 || bands[0].id != "acoustic-duo" || bands[1].id != "second-band" {
		t.Fatalf("bands: %+v", bands)
	}
	if bands[1].media != "/mp3/sl" || bands[0].media != filepath.Join(dir, "acoustic-duo", "media") {
		t.Errorf("media folders: %q, %q", bands[0].media, bands[1].media)
	}
	for i, want := range []string{"acoustic-duo", "Second Band"} {
		b, err := openBand(ctx, bands[i], server.DefaultSettings(), false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Editor.DB().Close() })
		if b.Name != want {
			t.Errorf("name %q, want %q", b.Name, want)
		}
	}

	broken := filepath.Join(dir, "kaputt", "setlist.sqlite")
	os.MkdirAll(filepath.Dir(broken), 0o755)
	os.WriteFile(broken, []byte("this is not a database, just some text that is long enough"), 0o644)
	if _, err := openBand(ctx, bandFiles{id: "kaputt", db: broken, setlists: t.TempDir()}, server.DefaultSettings(), false); err == nil {
		t.Error("a damaged database must give an error")
	}
}
