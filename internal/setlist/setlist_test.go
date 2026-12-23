package setlist

import (
	"testing"
)

func TestParseCSVSemicolonLatin1WithHeaderRows(t *testing.T) {
	csv := "SongName;Singer;Tune;Guitar;Duration;Reserve;LyricsFileName\r\n" +
		"Set 1;;;;;;Lyrics Link\r\n" +
		"\xdcber den Wolken;Ben;C;E;0,0025;;\xdcber den Wolken, Reinhard Mey\r\n" +
		"Reserve;;;;;;\r\n"
	entries, err := ParseCSV([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("got %d entries", len(entries))
	}
	if !entries[0].IsHeader || entries[0].SongName != "Set 1" {
		t.Errorf("header row: %+v", entries[0])
	}
	if entries[1].SongName != "Über den Wolken" || entries[1].Guitar != "E" || entries[1].LyricsFileName != "Über den Wolken, Reinhard Mey" {
		t.Errorf("song row: %+v", entries[1])
	}
	if entries[2].HasLyrics() {
		t.Errorf("reserve row should have no lyrics")
	}
}

func TestParseCSVCommaUTF8Quoted(t *testing.T) {
	csv := "\xef\xbb\xbfsongname,singer,tune,guitar,duration,reserve,lyricsfilename\n" +
		"Creep,Ben + Mia,G,DD,0.0029,x,\"Creep, Radiohead (Duett)\"\n"
	entries, err := ParseCSV([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].LyricsFileName != "Creep, Radiohead (Duett)" || entries[0].Reserve != "x" {
		t.Errorf("got %+v", entries)
	}
}

func TestParseCSVRejectsMissingColumns(t *testing.T) {
	if _, err := ParseCSV([]byte("a;b\n1;2\n")); err == nil {
		t.Error("expected error")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sl, err := s.Add("Gig", []Entry{{SongName: "A", LyricsFileName: "A"}, {SongName: "Set", IsHeader: true}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(sl.ID)
	if err != nil || got.Name != "Gig" || len(got.Entries) != 2 {
		t.Fatalf("get: %+v %v", got, err)
	}
	list, _ := s.List()
	if len(list) != 1 || list[0].SongCount != 1 {
		t.Errorf("list: %+v", list)
	}
	if _, err := s.Get("../etc"); err != ErrNotFound {
		t.Errorf("invalid id should be not found, got %v", err)
	}
	if err := s.Delete(sl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(sl.ID); err != ErrNotFound {
		t.Errorf("deleted setlist still there")
	}
}

func TestValidFileName(t *testing.T) {
	for name, want := range map[string]bool{
		"Creep, Radiohead (Duett)": true, "../secret": false, `a\b`: false, "": false, "..": false,
	} {
		if ValidFileName(name) != want {
			t.Errorf("ValidFileName(%q) != %v", name, want)
		}
	}
}
