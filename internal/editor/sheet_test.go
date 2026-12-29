package editor

import (
	"context"
	"testing"
)

// The keyboarder gets the sheet that fits the key of the singers in the setlist, with the semitones to transpose.
func TestSheetPerKey(t *testing.T) {
	ctx := context.Background()
	d := openDemo(t)
	exec := func(q string) {
		t.Helper()
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// Black Velvet (id 3): 1. Lena in Am, 2. Mia in Gm.
	exec(`UPDATE arrangement_cast SET song_key = CASE priority WHEN 1 THEN 'Am' ELSE 'Gm' END WHERE arrangement_id = 3`)
	exec(`INSERT INTO sheet (id, title, content_html, song_key) VALUES (1, 'BV', '', 'Am')`)
	exec(`INSERT INTO arrangement_sheet (arrangement_id, sheet_id) VALUES (3, 1)`)

	stage := func(singer int64) (id int64, transpose *int, key string) {
		t.Helper()
		rep, err := LoadRepertoire(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		sl := &Setlist{Present: []int64{singer}, Sections: []Section{{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 3}}}}}
		e := StageSetlist(sl, rep)[1]
		return e.SheetID, e.Transpose, e.Key
	}
	if id, n, key := stage(2); id != 1 || n == nil || *n != 0 || key != "Am" {
		t.Errorf("Lena: %d %v %s", id, n, key)
	}
	if id, n, key := stage(1); id != 1 || n == nil || *n != -2 || key != "Gm" {
		t.Errorf("Mia: %d %v %s", id, n, key)
	}
	// A second sheet in her key wins; without a key it does not.
	exec(`INSERT INTO sheet (id, title, content_html) VALUES (2, 'A first by title', '')`)
	exec(`INSERT INTO arrangement_sheet (arrangement_id, sheet_id) VALUES (3, 2)`)
	if id, n, _ := stage(1); id != 1 || n == nil || *n != -2 {
		t.Errorf("sheet without key preferred: %d %v", id, n)
	}
	exec(`UPDATE sheet SET song_key = 'Gm' WHERE id = 2`)
	if id, n, _ := stage(1); id != 2 || n == nil || *n != 0 {
		t.Errorf("own sheet not used: %d %v", id, n)
	}
	exec(`UPDATE sheet SET is_white = 1 WHERE id = 2`)
	for singer, want := range map[int64]bool{1: true, 2: false} { // each sheet has its own background
		rep, err := LoadRepertoire(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		sl := &Setlist{Present: []int64{singer}, Sections: []Section{{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 3}}}}}
		if got := StageSetlist(sl, rep)[1].SheetWhite; got != want {
			t.Errorf("singer %d: white %v, want %v", singer, got, want)
		}
	}
	// Nothing to compare: a sheet, but no number.
	exec(`UPDATE sheet SET song_key = NULL`)
	if id, n, _ := stage(1); id == 0 || n != nil {
		t.Errorf("without keys: %d %v", id, n)
	}
}
