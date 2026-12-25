package lyrics

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/db"
)

func openDemo(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := db.LoadDemo(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	return d
}

func writeDocx(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("word/document.xml")
	w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:rPr><w:color w:val="00FFFF"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`))
	zw.Close()
	f.Close()
}

func TestImportLinksArrangementsAndIsRepeatable(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	dir := t.TempDir()
	writeDocx(t, filepath.Join(dir, "Angels, Robbie Williams.docx"), "I sit and wait")
	writeDocx(t, filepath.Join(dir, "Nur Datei, Niemand.docx"), "x")
	os.WriteFile(filepath.Join(dir, "Kaputt, Band.docx"), []byte("no zip"), 0o644)

	r, err := s.ImportDocx(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Imported != 2 || r.Linked != 2 || len(r.Failed) != 1 || r.Failed[0] != "Kaputt, Band" {
		t.Fatalf("report %+v", r) // demo: "Angels" and "Angels (L)" use the same file
	}
	l, err := s.ByTitle(ctx, "angels, robbie williams")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.HTML, `<span data-voice="2"`) || len(l.Songs) != 2 {
		t.Errorf("text %+v", l)
	}

	// Edit, then import again: nothing is overwritten.
	if _, err := s.Update(ctx, l.ID, l.Title, "<p>neu</p>", "", l.Revision); err != nil {
		t.Fatal(err)
	}
	r, _ = s.ImportDocx(ctx, dir)
	if r.Imported != 0 || r.Existing != 2 {
		t.Errorf("second import %+v", r)
	}
	if l, _ = s.Get(ctx, l.ID); l.HTML != "<p>neu</p>" || l.Revision != 2 {
		t.Errorf("after reimport %+v", l)
	}
}

func TestUpdateDetectsConflictsAndDuplicates(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	a, err := s.Create(ctx, "  Song A,   Band ", `<p onclick="x">Hallo<script>x</script></p>`, "")
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "Song A, Band" || a.HTML != "<p>Hallo</p>" || a.Revision != 1 {
		t.Fatalf("created %+v", a)
	}
	if _, err := s.Create(ctx, "song a, band", "", ""); !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate: %v", err)
	}
	if _, err := s.Create(ctx, "  ", "", ""); !errors.Is(err, ErrTitle) {
		t.Errorf("empty title: %v", err)
	}
	if _, err := s.Update(ctx, a.ID, a.Title, "<p>v2</p>", "", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, a.ID, a.Title, "<p>stale</p>", "", 1); !errors.Is(err, ErrConflict) {
		t.Errorf("stale update: %v", err)
	}
	if _, err := s.Update(ctx, 999, "x", "", "", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestTitlesLowerUmlauts(t *testing.T) {
	d := openDemo(t)
	if _, err := d.Exec(`INSERT INTO lyrics(title, content_html) VALUES ('Westerland, Die Ärzte', '')`); err != nil {
		t.Fatal(err)
	}
	titles, err := NewStore(d).Titles(context.Background())
	if err != nil || !titles["westerland, die ärzte"] {
		t.Errorf("titles: %v %v", titles, err)
	}
}

func TestSetSongs(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	a, _ := s.Create(ctx, "A", "", "")
	b, _ := s.Create(ctx, "B", "", "")
	s.SetSongs(ctx, a.ID, []int64{1, 2})
	got, err := s.SetSongs(ctx, b.ID, []int64{2})
	if err != nil || len(got.Songs) != 1 || got.Songs[0].ID != 2 {
		t.Fatalf("b %+v %v", got, err)
	}
	// Song 2 has both now. Taking a text away also takes it from the singers who had chosen it.
	if got, _ := s.Get(ctx, a.ID); len(got.Songs) != 2 {
		t.Errorf("a should keep both songs: %+v", got.Songs)
	}
	if _, err := s.db.Exec(`UPDATE arrangement_cast SET lyrics_id = ? WHERE arrangement_id = 2`, a.ID); err != nil {
		t.Fatal(err)
	}
	var chosen int
	count := func() int {
		s.db.QueryRow(`SELECT count(*) FROM arrangement_cast WHERE lyrics_id = ?`, a.ID).Scan(&chosen)
		return chosen
	}
	if s.SetSongs(ctx, a.ID, []int64{2, 3}); count() == 0 {
		t.Error("choice lost although the song still has the text")
	}
	if got, err := s.SetSongs(ctx, a.ID, []int64{1}); err != nil || len(got.Songs) != 1 || got.Songs[0].ID != 1 || count() != 0 {
		t.Errorf("a should keep only song 1: %+v %v, chosen %d", got.Songs, err, chosen)
	}
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].Title != "B" {
		t.Errorf("list %+v", list)
	}
}

func TestColors(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	c, err := s.Colors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Voices) != 7 || c.Voices[2].Key != "duet" || c.Voices[2].Color != "#00ff00" {
		t.Fatalf("voices: %+v", c.Voices)
	}
	var mia PersonColor
	for _, p := range c.Persons {
		if p.Name == "Mia" {
			mia = p
		}
	}
	if mia.Color != "#ff0000" {
		t.Fatalf("Mia: %+v", mia)
	}
	got, err := s.SaveColors(ctx, Colors{
		Voices: []Voice{{Key: "all", Label: "Alle zusammen", Color: "#FF1493", Button: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if v := got.Voices[3]; v.Label != "Alle zusammen" || v.Color != "#ff1493" || !v.Button {
		t.Errorf("all: %+v", v)
	}
	if got.Voices[0].Label != "Hauptstimme" {
		t.Errorf("unchanged voice lost: %+v", got.Voices[0])
	}
	for _, p := range got.Persons {
		if p.ID == mia.ID && p != mia {
			t.Errorf("Mia changed: %+v", p)
		}
	}
	for _, bad := range []Colors{
		{Voices: []Voice{{Key: "x", Label: "X", Color: "#ffffff"}}},
		{Voices: []Voice{{Key: "1", Label: "A", Color: "red"}}},
		{Persons: []PersonColor{{ID: mia.ID, Color: "#00ff00"}}},
	} {
		if _, err := s.SaveColors(ctx, bad); !errors.Is(err, ErrColor) {
			t.Errorf("%+v: want ErrColor, got %v", bad, err)
		}
	}
	l, err := s.Create(ctx, "Alle singen, Band", "", ModePersons)
	if err != nil || l.Mode != ModePersons {
		t.Fatalf("create persons mode: %+v %v", l, err)
	}
	if l, err = s.Update(ctx, l.ID, l.Title, "<p>x</p>", "", l.Revision); err != nil || l.Mode != ModePersons {
		t.Errorf("update keeps mode: %+v %v", l, err)
	}
	if _, err = s.Update(ctx, l.ID, l.Title, "<p>x</p>", "rainbow", l.Revision); !errors.Is(err, ErrColor) {
		t.Errorf("bad mode: %v", err)
	}
}

func TestMapImportedColors(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	l, err := s.Create(ctx, "Alt, Band", `<p><span data-color="#00ff00">Duett</span><span data-color="#ff0000">rot</span>`+
		`<span data-color="#ff9900" data-font="mono">↓↑</span><span data-color="#ff9900">Klatschen</span></p>`, "")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.MapImportedColors(ctx); err != nil || n != 1 {
		t.Fatalf("map: %d %v", n, err)
	}
	got, _ := s.Get(ctx, l.ID)
	want := `<p><span data-voice="duet">Duett</span><span data-color="#ff0000">rot</span>` +
		`<span data-color="#ff9900" data-font="mono">↓↑</span><span data-voice="audience">Klatschen</span></p>`
	if got.HTML != want || got.Revision != l.Revision {
		t.Errorf("got %s (rev %d)", got.HTML, got.Revision)
	}
	if n, _ := s.MapImportedColors(ctx); n != 0 {
		t.Errorf("ran twice: %d", n)
	}
}

func TestPrintColors(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	c, err := s.Colors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.PrintMulti != DefaultPrintMulti {
		t.Errorf("printMulti: %q", c.PrintMulti)
	}
	var ben PersonColor
	for _, p := range c.Persons {
		if p.Name == "Ben" {
			ben = p
		}
	}
	if ben.PrintColor != "#00b050" || ben.Color != "#00ff00" {
		t.Fatalf("Ben: %+v", ben)
	}
	got, err := s.SaveColors(ctx, Colors{PrintMulti: "#CC6600"})
	if err != nil {
		t.Fatal(err)
	}
	if got.PrintMulti != "#cc6600" {
		t.Errorf("printMulti: %q", got.PrintMulti)
	}
	if _, err := s.SaveColors(ctx, Colors{PrintMulti: "orange"}); !errors.Is(err, ErrColor) {
		t.Errorf("want ErrColor, got %v", err)
	}
}
