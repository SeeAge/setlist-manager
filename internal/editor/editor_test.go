package editor

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/db"
)

func openDemo(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if ok, err := db.LoadDemo(context.Background(), d); err != nil || !ok {
		t.Fatalf("demo: %v %v", ok, err)
	}
	return d
}

func TestRepertoire(t *testing.T) {
	rep, err := LoadRepertoire(context.Background(), openDemo(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Arrangements) != 23 || len(rep.Persons) != 7 || len(rep.Transitions) != 1 {
		t.Fatalf("got %d arrangements, %d persons, %d transitions", len(rep.Arrangements), len(rep.Persons), len(rep.Transitions))
	}
	var bv *Arrangement
	for i := range rep.Arrangements {
		if rep.Arrangements[i].Title == "Black Velvet" {
			bv = &rep.Arrangements[i]
		}
	}
	if bv == nil || len(bv.Casts) != 2 || bv.Casts[0].Singers[0] != 2 || bv.Lyrics != "Black Velvet, Alannah Myles" {
		t.Fatalf("Black Velvet: %+v", bv)
	}
}

func TestChooseCast(t *testing.T) {
	a := &Arrangement{Casts: []Cast{
		{ID: 1, Priority: 1, Mode: "persons", Singers: []int64{2}},
		{ID: 2, Priority: 2, Mode: "persons", Singers: []int64{1}},
	}}
	if c := ChooseCast(a, nil, map[int64]bool{1: true, 2: true}); c.ID != 1 {
		t.Errorf("both present: want cast 1, got %d", c.ID)
	}
	// Like "Black Velvet" in the sheet: Lena absent -> 2nd singer Mia.
	if c := ChooseCast(a, nil, map[int64]bool{1: true}); c.ID != 2 {
		t.Errorf("Lena absent: want cast 2, got %d", c.ID)
	}
	if c := ChooseCast(a, nil, map[int64]bool{}); c != nil {
		t.Errorf("nobody present: want nil, got %d", c.ID)
	}
	fixed := int64(2)
	if c := ChooseCast(a, &fixed, map[int64]bool{1: true, 2: true}); c.ID != 2 {
		t.Errorf("fixed cast ignored")
	}
	all := &Arrangement{Casts: []Cast{{ID: 3, Mode: "all"}}}
	if c := ChooseCast(all, nil, nil); c == nil || CastLabel(c, nil) != "Alle" {
		t.Errorf("Alle should always fit")
	}
}

func TestSetlistName(t *testing.T) {
	for _, c := range []struct{ band, date, occasion, venue, want string }{
		{"First Band", "2026-12-21", "Christmas market", "Springfield", "First Band - 26-12-21 - Christmas market Springfield"},
		{"First Band", "2026-12-21", " Christmas  market springfield", "Springfield", "First Band - 26-12-21 - Christmas  market springfield"},
		{"First Band", "2026-12-21", "Autumn party", "Au", "First Band - 26-12-21 - Autumn party Au"},
		{"First Band", "2026-12-21", "", "Springfield", "First Band - 26-12-21 - Springfield"},
		{"First Band", "2026-12-21", "Christmas market", "", "First Band - 26-12-21 - Christmas market"},
		{"First Band", "2026-12-21", "", "", "First Band - 26-12-21"},
		{"", "2026-12-21", "", "Springfield", "26-12-21 - Springfield"},
		{"First Band", "", "", "", "First Band"},
	} {
		if got := setlistName(c.band, c.date, c.occasion, c.venue); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

func TestStoreRoundTripAndConflict(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	s.SetBand("First Band")
	id, err := s.Create(ctx, &Setlist{Name: "ignored", Gig: Gig{Date: "2026-12-21", Venue: "Springfield"}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	sl, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if sl.Name != "First Band - 26-12-21 - Springfield" || len(sl.Sections) != 4 || len(sl.Present) != 4 {
		t.Fatalf("new setlist: %+v", sl)
	}

	paula, lena := int64(5), int64(2)
	sl.Present = []int64{1, 3, 4} // Lena absent
	sl.Substitutes = []Substitute{{PersonID: paula, Role: "vocal", ReplacesPersonID: &lena}}
	sl.PaddingPct = 10
	sl.Sections[0].Entries = []Entry{{ArrangementID: 3}, {ArrangementID: 21}, {ArrangementID: 10, IsReserve: true}}
	sl.Sections[1].Entries = []Entry{{ArrangementID: 3}} // Black Velvet twice is allowed
	v, err := s.Save(ctx, id, sl, "test")
	if err != nil || v != 2 {
		t.Fatalf("save: %v, version %d", err, v)
	}
	got, _ := s.Get(ctx, id)
	if len(got.Sections[0].Entries) != 3 || !got.Sections[0].Entries[2].IsReserve || len(got.Substitutes) != 1 ||
		*got.Substitutes[0].ReplacesPersonID != lena || len(got.Present) != 3 {
		t.Fatalf("after save: %+v", got)
	}

	// A second client still has version 1.
	sl.Version = 1
	if _, err := s.Save(ctx, id, sl, "other"); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}

	bad := *got
	bad.Sections = []Section{{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 999}}}}
	if _, err := s.Save(ctx, id, &bad, "test"); !errors.As(err, new(ValidationError)) {
		t.Fatalf("unknown song: want validation error, got %v", err)
	}

	rep, _ := LoadRepertoire(ctx, s.DB())
	stage := StageSetlist(got, rep)
	// Set 1 header, Black Velvet (Mia, 2nd singer), !Moderation, Africa (reserve), Set 2 header, Black Velvet, Zugabe header.
	if len(stage) != 7 || !stage[0].IsHeader || stage[1].Singer != "Mia" || stage[1].Guitar != "Es" || stage[1].Tune != "-1HT" {
		t.Fatalf("stage: %+v", stage)
	}
	if stage[1].Duration != "5:15" { // 286 s + 10 %
		t.Errorf("padded duration: %s", stage[1].Duration)
	}
	if stage[0].BPM != 0 || stage[1].BPM != 91 || stage[3].BPM != 93 {
		t.Errorf("tempo for the metronome: %v %v %v", stage[0].BPM, stage[1].BPM, stage[3].BPM)
	}
	if stage[3].Reserve != "x" || stage[3].SongName != "Africa" {
		t.Errorf("reserve: %+v", stage[3])
	}

	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].SongCount != 2 {
		t.Fatalf("list: %+v", list)
	}
	if err := s.Delete(ctx, id, "test"); err != nil {
		t.Fatal(err)
	}
	var gigs int
	s.DB().QueryRow(`SELECT count(*) FROM gig`).Scan(&gigs)
	if gigs != 1 {
		t.Errorf("the gig is gone with its setlist")
	}
}

func TestBreakAfterSet(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	id, err := s.Create(ctx, &Setlist{Gig: Gig{Date: "2026-12-21"}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	sl, _ := s.Get(ctx, id)
	// Sections of a new setlist: Set 1, Set 2, Zugabe, Reserve.
	sl.Sections[0].Entries = []Entry{{ArrangementID: 3}}
	sl.Sections[0].BreakAfterSec = 20 * 60
	sl.Sections[1].Entries = []Entry{{ArrangementID: 21}}
	sl.Sections[2].BreakAfterSec = 15 * 60 // after the last played section: not on stage
	if _, err := s.Save(ctx, id, sl, "test"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, id)
	if got.Sections[0].BreakAfterSec != 1200 || got.Sections[2].BreakAfterSec != 900 {
		t.Fatalf("break not stored: %+v", got.Sections)
	}

	rep, _ := LoadRepertoire(ctx, s.DB())
	breaks := 0
	for i, e := range StageSetlist(got, rep) {
		if e.IsBreak {
			breaks++
			if i != 2 || e.SongName != "Pause (20 min)" || e.Duration != "20:00" {
				t.Errorf("break row %d: %+v", i, e)
			}
		}
	}
	if breaks != 1 {
		t.Errorf("want 1 break row, got %d", breaks)
	}

	list, _ := s.List(ctx)
	// Black Velvet 286 s + Africa 295 s (demo) with 7 % default padding; the break after the encore does not count.
	if len(list) != 1 || list[0].BreakCount != 1 || list[0].BreakSec != 1200 || list[0].DurationSec == 0 {
		t.Fatalf("list: %+v", list)
	}

	got.Sections[0].BreakAfterSec = 5 * 3600
	if _, err := s.Save(ctx, id, got, "test"); !errors.As(err, new(ValidationError)) {
		t.Fatalf("5 h break: want validation error, got %v", err)
	}
}

func TestPrintSizes(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	if sizes, err := s.PrintSizes(ctx); err != nil || len(sizes) != 0 {
		t.Fatalf("empty: %v %v", sizes, err)
	}
	if _, err := s.SetPrintSize(ctx, "stage", 140); err != nil {
		t.Fatal(err)
	}
	sizes, err := s.SetPrintSize(ctx, "large", 80)
	if err != nil || sizes["stage"] != 140 || sizes["large"] != 80 {
		t.Fatalf("sizes: %v %v", sizes, err)
	}
	for _, bad := range []struct {
		profile string
		pct     int
	}{{"stage", 10}, {"stage", 400}, {"../x", 100}, {"", 100}} {
		var ve ValidationError
		if _, err := s.SetPrintSize(ctx, bad.profile, bad.pct); !errors.As(err, &ve) {
			t.Errorf("%v: want ValidationError, got %v", bad, err)
		}
	}
}

func TestPrintColumns(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	if c, err := s.PrintColumns(ctx); err != nil || len(c) != 0 {
		t.Fatalf("empty: %v %v", c, err)
	}
	if _, err := s.SetPrintColumns(ctx, "mixer", []string{"title", "nr", "startBy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPrintColumns(ctx, "stage", []string{"title"}); err != nil {
		t.Fatal(err)
	}
	c, err := s.PrintColumns(ctx)
	if err != nil || strings.Join(c["mixer"], " ") != "title nr startBy" || len(c["stage"]) != 1 {
		t.Fatalf("columns: %v %v", c, err)
	}
	// No columns = back to the standard, other versions stay.
	if c, err = s.SetPrintColumns(ctx, "mixer", nil); err != nil || c["mixer"] != nil || len(c["stage"]) != 1 {
		t.Fatalf("reset: %v %v", c, err)
	}
	for _, bad := range []struct {
		profile string
		keys    []string
	}{{"gema", []string{"title"}}, {"../x", []string{"title"}}, {"stage", []string{"guitar"}},
		{"stage", []string{"title", "title"}}, {"stage", []string{"title", "<b>"}}} {
		var ve ValidationError
		if _, err := s.SetPrintColumns(ctx, bad.profile, bad.keys); !errors.As(err, &ve) {
			t.Errorf("%v: want ValidationError, got %v", bad, err)
		}
	}
}

func TestPrintWidths(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	if w, err := s.PrintWidths(ctx); err != nil || len(w) != 0 {
		t.Fatalf("empty: %v %v", w, err)
	}
	if _, err := s.SetPrintWidths(ctx, "mixer", map[string]float64{"title": 30.5, "startBy": 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPrintWidths(ctx, "gema", map[string]float64{"artist": 40}); err != nil {
		t.Fatal(err)
	}
	w, err := s.PrintWidths(ctx)
	if err != nil || w["mixer"]["title"] != 30.5 || w["mixer"]["startBy"] != 10 || w["gema"]["artist"] != 40 {
		t.Fatalf("widths: %v %v", w, err)
	}
	// No widths = automatic again, other versions stay.
	if w, err = s.SetPrintWidths(ctx, "mixer", nil); err != nil || w["mixer"] != nil || len(w["gema"]) != 1 {
		t.Fatalf("reset: %v %v", w, err)
	}
	for _, bad := range []struct {
		profile string
		widths  map[string]float64
	}{{"../x", nil}, {"stage", map[string]float64{"<b>": 10}}, {"stage", map[string]float64{"title": 0}}, {"stage", map[string]float64{"title": 101}}} {
		if _, err := s.SetPrintWidths(ctx, bad.profile, bad.widths); !errors.As(err, new(ValidationError)) {
			t.Errorf("%v: want ValidationError, got %v", bad, err)
		}
	}
}

func TestStageColumns(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	if _, err := s.SetPrintColumns(ctx, "stage", []string{"title"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetStageColumns(ctx, "keyboard", []string{"nr", "title", "key"}); err != nil {
		t.Fatal(err)
	}
	// Stored apart from the print versions.
	c, err := s.StageColumns(ctx)
	if err != nil || len(c) != 1 || strings.Join(c["keyboard"], " ") != "nr title key" {
		t.Fatalf("columns: %v %v", c, err)
	}
	if p, err := s.PrintColumns(ctx); err != nil || len(p) != 1 || len(p["stage"]) != 1 {
		t.Fatalf("print columns: %v %v", p, err)
	}
	var ve ValidationError
	if _, err := s.SetStageColumns(ctx, "stage", []string{"title"}); !errors.As(err, &ve) {
		t.Errorf("unknown view: want ValidationError, got %v", err)
	}
	if _, err := s.SetStageColumns(ctx, "vocals", []string{"singer"}); !errors.As(err, &ve) {
		t.Errorf("without title: want ValidationError, got %v", err)
	}
}

func TestStageColumnFields(t *testing.T) {
	rep := &Repertoire{Arrangements: []Arrangement{
		{ID: 1, Kind: "song", Title: "A", DurationSec: 200, Solos: "Git", StartBy: "Drums", Genre: "Rock", Year: 1999, Comment: "leise",
			Casts: []Cast{{ID: 1, Mode: "all", Bass: "Es", StartNote: "C"}}},
		{ID: 2, Kind: "filler", Title: "!Ansage", DurationSec: 30},
		{ID: 3, Kind: "medley", Title: "B"},
		{ID: 4, Kind: "song", Title: "C"},
	}}
	got := StageSetlist(&Setlist{PaddingPct: 10, Sections: []Section{
		{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 1}, {ArrangementID: 2}, {ArrangementID: 3}}},
		{Kind: "reserve", Name: "Reserve", Entries: []Entry{{ArrangementID: 4}}},
	}}, rep)
	a := got[1]
	if a.Nr != 1 || a.DurationSec != 200 || a.Duration != "3:40" || a.Bass != "Es" || a.StartNote != "C" ||
		a.Solos != "Git" || a.StartBy != "Drums" || a.Genre != "Rock" || a.Year != 1999 || a.Comment != "leise" {
		t.Errorf("fields: %+v", a)
	}
	if got[2].Nr != 0 || got[3].Nr != 2 || got[5].Nr != 0 {
		t.Errorf("numbers: filler %d, medley %d, reserve %d", got[2].Nr, got[3].Nr, got[5].Nr)
	}
}

func TestStageDuet(t *testing.T) {
	persons := []Person{{ID: 1, Name: "Mia"}, {ID: 2, Name: "Ben"}}
	rep := &Repertoire{Persons: persons, Arrangements: []Arrangement{
		{ID: 1, Kind: "song", Title: "A", Casts: []Cast{
			{ID: 1, Mode: "persons", Singers: []int64{1, 2}, Duet: true}, {ID: 2, Mode: "persons", Singers: []int64{1}}}},
		{ID: 2, Kind: "song", Title: "B", Casts: []Cast{{ID: 3, Mode: "persons", Singers: []int64{1, 2}}}},
	}}
	solo := int64(2)
	got := StageSetlist(&Setlist{Present: []int64{1, 2}, Sections: []Section{
		{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 1}, {ArrangementID: 1, CastID: &solo}, {ArrangementID: 2}}},
	}}, rep)
	if !got[1].Duet || got[1].Singer != "Mia&Ben" {
		t.Errorf("duet: %+v", got[1])
	}
	if got[2].Duet || got[3].Duet {
		t.Errorf("one singer or backing vocals are no duet: %+v %+v", got[2], got[3])
	}
}

// The setlist editor's song list filters on "Akustikgeeignet", so the repertoire must carry it.
func TestRepertoireAcousticOK(t *testing.T) {
	ctx := context.Background()
	d := openDemo(t)
	rep, err := LoadRepertoire(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range rep.Arrangements {
		if a.AcousticOK {
			n++
			if a.ID != 4 {
				t.Errorf("unexpected acousticOk on %d %q", a.ID, a.Title)
			}
		}
	}
	if n != 1 {
		t.Fatalf("got %d acoustic arrangements, want 1", n)
	}
}

// Settings stored when the live views and print versions had their former names stay in use.
func TestSettingsUnderFormerNames(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	for key, value := range map[string]string{
		stageColumnsKey: `{"buehne":["title","nr"],"metronom":["title"]}`,
		printColumnsKey: `{"mischer":["title","solos"],"licht":["title"],"lights":["title","nr"]}`,
		printSizesKey:   `{"gross":120,"stage":90}`,
	} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)`, key, value, now()); err != nil {
			t.Fatal(err)
		}
	}
	if c, err := s.StageColumns(ctx); err != nil || len(c) != 2 || len(c["vocals"]) != 2 || len(c["metronome"]) != 1 {
		t.Errorf("live views: %v %v", c, err)
	}
	if c, err := s.PrintColumns(ctx); err != nil || len(c) != 2 || len(c["mixer"]) != 2 || len(c["lights"]) != 2 {
		t.Errorf("print versions: %v %v", c, err)
	}
	if c, err := s.PrintSizes(ctx); err != nil || len(c) != 2 || c["large"] != 120 || c["stage"] != 90 {
		t.Errorf("print sizes: %v %v", c, err)
	}
	// Back to the standard also removes the value under the former name.
	if c, err := s.SetStageColumns(ctx, "vocals", nil); err != nil || len(c) != 1 || c["vocals"] != nil {
		t.Errorf("reset: %v %v", c, err)
	}
}
