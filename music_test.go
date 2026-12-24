package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/server"
)

func write(t *testing.T, file string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.WriteFile(file, []byte("ID3"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestChooseMusicFolder(t *testing.T) {
	s := newBandServer(t)
	write(t, filepath.Join(s.music.dir, "Loud", "Repertoire", "Angels.mp3"))
	write(t, filepath.Join(s.music.dir, "Loud", "Repertoire", "Lite", "Hallelujah.mp3"))
	write(t, filepath.Join(s.music.dir, "Loud", "@eaDir", "x.mp3"))
	write(t, filepath.Join(filepath.Dir(s.music.dir), "secret", "x.mp3"))
	s.want(201, "POST", "/api/bands", `{"name":"Duo"}`)

	var found server.MusicFolder
	json.Unmarshal([]byte(s.want(200, "GET", "/api/bands/folders?in=Loud", "")), &found)
	if !slices.Equal(found.Folders, []string{"Repertoire"}) || found.Files != 0 {
		t.Fatalf("folders: %+v", found)
	}
	for _, bad := range []string{"..", "../secret", "/etc", "missing", "Loud/../..", ""} {
		s.want(404, "GET", "/api/bands/folders?in="+bad, "")
		if bad != "" {
			s.want(404, "PUT", "/api/bands/duo/folder", `{"folder":"`+bad+`"}`)
		}
	}
	s.want(404, "PUT", "/api/bands/nobody/folder", `{"folder":"Loud"}`)

	// Two bands may use the same folder; it works at once and after a restart.
	for _, id := range []string{"duo", defaultBandID} {
		if got := s.want(200, "PUT", "/api/bands/"+id+"/folder", `{"folder":"Loud/Repertoire"}`); !strings.Contains(got, `"files":2`) {
			t.Fatalf("%s: %s", id, got)
		}
	}
	if got := s.want(200, "GET", "/bands/duo/api/media/files", ""); !strings.Contains(got, "Lite/Hallelujah.mp3") {
		t.Fatalf("files: %s", got)
	}
	s.want(204, "DELETE", "/api/bands/duo?name=Duo", "")
	s.want(200, "POST", "/api/bands/deleted/"+s.manage().Deleted[0].Folder+"/restore", "")
	if got := s.want(200, "GET", "/bands/duo/api/media/files", ""); !strings.Contains(got, "Lite/Hallelujah.mp3") {
		t.Fatalf("files after opening again: %s", got)
	}
	s.want(200, "PUT", "/api/bands/duo/folder", `{"folder":""}`)
	if got := s.want(200, "GET", "/bands/duo/api/media/files", ""); strings.Contains(got, "mp3") {
		t.Fatalf("files without a folder: %s", got)
	}
}

// The MP3 folders set with variables up to now are taken over once.
func TestTakeOverFormerFolder(t *testing.T) {
	music := musicFolder{t.TempDir()}
	for _, dir := range []string{"Loud/Repertoire", "Second Band/Songs"} {
		os.MkdirAll(music.at(dir), 0o755)
	}
	outside := t.TempDir()
	const hostMusic, hostMedia = "/volume1/nc/Music", "/volume1/nc/Music/Loud/Repertoire/"
	for _, c := range []struct {
		name, hostMusic, hostMedia, old, folder string
		chosen                                  bool
		root                                    string
	}{
		{"compose, first band", hostMusic, hostMedia, "/data/media", "Loud/Repertoire", true, music.at("Loud/Repertoire")},
		{"compose, same folder", hostMusic, hostMedia, "/data/musik/Loud/Repertoire", "Loud/Repertoire", true, music.at("Loud/Repertoire")},
		{"compose, further band", hostMusic, hostMedia, "/data/musik/Second Band/Songs", "Second Band/Songs", true, music.at("Second Band/Songs")},
		{"compose, other place", hostMusic, "/volume2/mp3", "/data/media", "", false, "/data/media"},
		{"compose, missing folder", hostMusic, hostMedia, "/data/musik/Gone", "", false, "/data/musik/Gone"},
		{"PC", "", "", music.at("Second Band/Songs"), "Second Band/Songs", true, music.at("Second Band/Songs")},
		{"PC, the music folder itself", "", "", music.dir, ".", true, music.dir},
		{"PC, other place", "", "", outside, "", false, outside},
		{"nothing set", "", "", "", "", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("SV_HOST_MUSIC", c.hostMusic)
			t.Setenv("SV_HOST_MEDIA", c.hostMedia)
			d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "x.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			f := bandFiles{media: filepath.Join(outside, "none"), former: formerSetting{"SV_X", c.old}}
			root, err := music.rootOf(t.Context(), d, f, slog.Default())
			if err != nil || root != c.root {
				t.Fatalf("root %q, %v, want %q", root, err, c.root)
			}
			folder, chosen, err := db.MediaFolder(t.Context(), d)
			if err != nil || folder != c.folder || chosen != c.chosen {
				t.Fatalf("stored %q, %v, %v", folder, chosen, err)
			}
			if c.chosen { // without the variable, and it does not win over the choice in the app
				for _, old := range []string{"", outside} {
					f.former.value = old
					if again, err := music.rootOf(t.Context(), d, f, slog.Default()); err != nil || again != root {
						t.Fatalf("second start: %q, %v", again, err)
					}
				}
			}
		})
	}
}
