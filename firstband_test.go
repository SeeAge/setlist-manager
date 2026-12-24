package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/accounts"
)

func TestFirstBandID(t *testing.T) {
	for _, c := range []struct {
		name, stored string
		notes, bands []string
		want         string // "" = error
	}{
		{"new installation", "", nil, nil, "first-band"},
		{"standard", "", nil, []string{"acoustic-duo", "first-band"}, "first-band"},
		{"note of an older version", "", []string{"loud-and-late", "Not an ID"}, []string{"acoustic-duo", "loud-and-late"}, "loud-and-late"},
		{"two notes", "", []string{"loud-and-late", "other"}, []string{"loud-and-late"}, ""},
		{"stored, note deleted", "loud-and-late", nil, []string{"acoustic-duo", "loud-and-late"}, "loud-and-late"},
		{"stored wins over notes", "loud-and-late", []string{"a", "b"}, []string{"loud-and-late"}, "loud-and-late"},
		{"only band without a note", "", nil, []string{"loud-and-late"}, "loud-and-late"},
		{"first by name", "", nil, []string{"b", "a"}, "a"},
		{"database gone", "loud-and-late", nil, []string{"acoustic-duo"}, ""},
		{"all bands gone", "loud-and-late", nil, nil, "loud-and-late"},
	} {
		dir := t.TempDir()
		bands := filepath.Join(dir, "bands")
		for _, n := range c.notes {
			write(t, filepath.Join(dir, n+noteSuffix))
		}
		for _, b := range c.bands {
			write(t, filepath.Join(bands, b, "setlist.sqlite"))
		}
		if got, err := firstBandID(c.stored, dir, bands); got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
}

// Without this the app would start empty next to the real database.
func TestDatabaseOfOldVersionStopsStart(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "setlist.sqlite"))
	if _, err := firstBandID("", dir, filepath.Join(dir, "bands")); err == nil {
		t.Fatal("no error")
	}
}

func TestFirstBandIsRemembered(t *testing.T) {
	dir := t.TempDir()
	bands := filepath.Join(dir, "bands")
	write(t, filepath.Join(bands, "acoustic-duo", "setlist.sqlite"))
	write(t, filepath.Join(bands, "loud-and-late", "setlist.sqlite"))
	note := filepath.Join(dir, "loud-and-late"+noteSuffix)
	write(t, note)
	users, err := accounts.Open(t.Context(), filepath.Join(dir, "users.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer users.Close()
	start := func(openErr error) (string, error) {
		return openFirstBand(context.Background(), func(string) error { return openErr }, users, dir, bands)
	}
	if _, err := start(errors.New("damaged")); err == nil {
		t.Fatal("no error")
	}
	if id, _ := users.FirstBand(t.Context()); id != "" {
		t.Fatalf("remembered although it could not be opened: %q", id)
	}
	for range 2 {
		if id, err := start(nil); err != nil || id != "loud-and-late" {
			t.Fatalf("%q, %v", id, err)
		}
		os.Remove(note) // no longer needed after the first start
	}
}

func TestFormerSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SV_DB", filepath.Join(dir, "setlist.sqlite"))
	if err := checkFormerSettings(filepath.Join(dir, "bands")); err != nil {
		t.Errorf("same data folder: %v", err)
	}
	if err := checkFormerSettings(filepath.Join(dir, "other", "bands")); err == nil {
		t.Error("another data folder must stop the start")
	}
}
