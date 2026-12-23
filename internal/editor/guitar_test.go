package editor

import (
	"context"
	"strings"
	"testing"
)

func TestStageGuitarChanges(t *testing.T) {
	song := func(id int64, guitar, solos string) Arrangement {
		return Arrangement{ID: id, Title: "Song" + string(rune('A'+id-1)), Kind: "song", DurationSec: 200, Solos: solos,
			Casts: []Cast{{ID: id * 10, Priority: 1, Mode: "all", Guitar: guitar}}}
	}
	rep := &Repertoire{Arrangements: []Arrangement{
		song(1, "E", ""), song(2, "E", ""), song(3, "DD", ""), song(4, "DD", "Akustik"), song(5, "DD", ""),
		{ID: 6, Title: "!Gitarrenwechsel", Kind: "filler", DurationSec: 60},
		song(7, "E", ""), song(8, "Es", ""),
	}}
	ids := func(xs ...int64) []Entry {
		out := []Entry{}
		for _, x := range xs {
			out = append(out, Entry{ArrangementID: x})
		}
		return out
	}
	sl := &Setlist{Sections: []Section{
		{Kind: "set", Name: "Set 1", Entries: ids(1, 2, 3, 4, 5, 6, 7)},
		// New set: no change before its first song, although the guitar differs from the last song of set 1.
		{Kind: "set", Name: "Set 2", Entries: ids(8)},
	}}
	got := []string{}
	for _, e := range StageSetlist(sl, rep) {
		got = append(got, e.SongName)
	}
	// SongD (acoustic, DD) → SongE (DD): no change after the acoustic song while Git stays the same.
	want := "Set 1,SongA,SongB,!Gitarrenwechsel,SongC,!Akustikgitarre,SongD,SongE,!Gitarrenwechsel,SongG,Set 2,SongH"
	if strings.Join(got, ",") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, ","), want)
	}
}

func TestSkipChangeStoredAndRespected(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	sl := &Setlist{Gig: Gig{Date: "2026-12-24"}, Sections: []Section{{Kind: "set", Name: "Set 1",
		Entries: []Entry{{ArrangementID: 3}, {ArrangementID: 1, SkipChange: true}}}}}
	id, err := s.Create(ctx, sl, "test")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if e := got.Sections[0].Entries; e[0].SkipChange || !e[1].SkipChange {
		t.Fatalf("skipChange not stored: %+v", e)
	}

	rep := &Repertoire{Arrangements: []Arrangement{
		{ID: 1, Title: "A", Kind: "song", Casts: []Cast{{ID: 1, Mode: "all", Guitar: "E"}}},
		{ID: 2, Title: "B", Kind: "song", Casts: []Cast{{ID: 2, Mode: "all", Guitar: "DD"}}},
	}}
	stage := StageSetlist(&Setlist{Sections: []Section{{Kind: "set", Name: "Set 1",
		Entries: []Entry{{ArrangementID: 1}, {ArrangementID: 2, SkipChange: true}}}}}, rep)
	for _, e := range stage {
		if e.SongName == "!Gitarrenwechsel" {
			t.Fatal("switched-off change is on the stage")
		}
	}
}
