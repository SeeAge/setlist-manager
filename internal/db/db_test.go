package db

import (
	"context"
	"path/filepath"
	"testing"
)

// A database from the first version with sheets (one per song, column arrangement.sheet_id) keeps its links.
func TestMoveSheetLinks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DROP TABLE arrangement_sheet; ALTER TABLE sheet DROP COLUMN song_key; ALTER TABLE sheet DROP COLUMN is_white;
		ALTER TABLE arrangement ADD COLUMN sheet_id INTEGER REFERENCES sheet(id) ON DELETE SET NULL;
		INSERT INTO sheet (id, title, content_html) VALUES (7, 'Angels', '');
		INSERT INTO song (id, title) VALUES (1, 'Angels');
		INSERT INTO arrangement (id, song_id, stage_title, sheet_id) VALUES (1, 1, 'Angels', 7), (2, 1, 'Angels (L)', NULL)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	for range 2 { // the second start changes nothing
		if d, err = Open(ctx, path); err != nil {
			t.Fatal(err)
		}
		var n, arr, sheet int
		if err := d.QueryRow(`SELECT count(*), max(arrangement_id), max(sheet_id) FROM arrangement_sheet`).Scan(&n, &arr, &sheet); err != nil || n != 1 || arr != 1 || sheet != 7 {
			t.Errorf("links: %d %d %d %v", n, arr, sheet, err)
		}
		var white bool
		if err := d.QueryRow(`SELECT is_white FROM sheet WHERE id = 7`).Scan(&white); err != nil || white {
			t.Errorf("old sheets stay on black: %v %v", white, err)
		}
		if has, _ := HasColumn(ctx, d, "arrangement", "sheet_id"); has {
			t.Error("old column stays")
		}
		d.Close()
	}
}

// "Song 2" by Blur: the import took the number for a duplicate marker. Only that case is repaired.
func TestFixNumberedTitles(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO song (id, artist, title) VALUES (1, 'Blur', 'Song'), (2, 'Robbie Williams', 'Angels'), (3, 'X', 'Hallelujah');
		INSERT INTO arrangement (song_id, stage_title, variant_label) VALUES (1, 'Song 2', NULL), (2, 'Engel', NULL),
			(3, 'Hallelujah', NULL), (3, 'Hallelujah 2', NULL)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var got string
	if err := d.QueryRow(`SELECT group_concat(title, '|') FROM (SELECT title FROM song ORDER BY id)`).Scan(&got); err != nil || got != "Song 2|Angels|Hallelujah" {
		t.Fatalf("%q %v", got, err)
	}
}

// Before the page for gigs, a gig only stored who was present. Active singers of the band who are missing were absent.
func TestAddAbsentSingers(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`ALTER TABLE gig_participant DROP COLUMN attendance; ALTER TABLE gig DROP COLUMN state; ALTER TABLE gig DROP COLUMN version;
		ALTER TABLE gig DROP COLUMN pa; ALTER TABLE gig DROP COLUMN approx;
		INSERT INTO person (id, name, is_member, is_active) VALUES (1, 'Mia', 1, 1), (2, 'Lena', 1, 1), (3, 'Hugo', 1, 1), (4, 'Paula', 0, 1), (5, 'Nora', 1, 0);
		INSERT INTO song (id, title) VALUES (1, 'Angels');
		INSERT INTO arrangement (id, song_id, stage_title) VALUES (1, 1, 'Angels');
		INSERT INTO arrangement_cast (id, arrangement_id, priority) VALUES (1, 1, 1);
		INSERT INTO arrangement_cast_singer (cast_id, person_id, position) VALUES (1, 1, 1), (1, 2, 2), (1, 4, 3), (1, 5, 4);
		INSERT INTO gig (id, date) VALUES (1, '2026-01-01');
		INSERT INTO gig_participant (gig_id, person_id) VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	for range 2 { // the second start changes nothing
		if d, err = Open(ctx, path); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := d.QueryRow(`SELECT group_concat(person_id || COALESCE(attendance, ''), ' ') || ' ' || (SELECT state || version FROM gig)
			FROM (SELECT * FROM gig_participant ORDER BY person_id)`).Scan(&got); err != nil || got != "1 2absent confirmed1" {
			t.Errorf("%q %v", got, err)
		}
		d.Close()
	}
}

// Before a song could have several lyrics, the link was in arrangement.lyrics_id, or only in the name of the old file.
func TestMoveLyricsLinks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DROP TABLE arrangement_lyrics; ALTER TABLE arrangement_cast DROP COLUMN lyrics_id;
		ALTER TABLE arrangement ADD COLUMN lyrics_id INTEGER REFERENCES lyrics(id) ON DELETE SET NULL;
		INSERT INTO lyrics (id, title, content_html) VALUES (7, 'Angels, Robbie Williams', ''), (8, 'Westerland, Die Ärzte', '');
		INSERT INTO media_file (id, kind, legacy_ref) VALUES (1, 'lyrics', 'westerland, Die Ärzte.docx'), (2, 'lyrics', 'Unknown');
		INSERT INTO song (id, title) VALUES (1, 'Angels'), (2, 'Westerland');
		INSERT INTO arrangement (id, song_id, stage_title, lyrics_id, lyrics_file_id) VALUES
			(1, 1, 'Angels', 7, 1), (2, 2, 'Westerland', NULL, 1), (3, 1, 'Angels (L)', NULL, 2), (4, 1, 'Angels (X)', NULL, NULL);
		INSERT INTO arrangement_cast (arrangement_id, priority) VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	for range 2 { // the second start changes nothing
		if d, err = Open(ctx, path); err != nil {
			t.Fatal(err)
		}
		var links string
		if err := d.QueryRow(`SELECT group_concat(arrangement_id || '-' || lyrics_id, ' ') FROM
			(SELECT * FROM arrangement_lyrics ORDER BY arrangement_id)`).Scan(&links); err != nil || links != "1-7 2-8" {
			t.Errorf("links: %q %v", links, err)
		}
		if has, _ := HasColumn(ctx, d, "arrangement", "lyrics_id"); has {
			t.Error("old column stays")
		}
		if has, _ := HasColumn(ctx, d, "arrangement_cast", "lyrics_id"); !has {
			t.Error("no choice per cast")
		}
		d.Close()
	}
}

// Before 30.12.2026 a gig could only be cancelled, no matter by whom. Existing gigs keep their status and what belongs to them.
func TestAllowCancelledByBand(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`ALTER TABLE gig DROP COLUMN state;
		ALTER TABLE gig ADD COLUMN state TEXT NOT NULL DEFAULT 'confirmed' CHECK (state IN ('application','inquiry','confirmed','cancelled'));
		INSERT INTO person (id, name) VALUES (1, 'Lena');
		INSERT INTO gig (id, date, state) VALUES (1, '2026-01-01', 'cancelled'), (2, '2026-01-02', 'inquiry'), (3, '2026-01-03', 'confirmed');
		INSERT INTO gig_participant (gig_id, person_id) VALUES (1, 1);
		INSERT INTO setlist (id, gig_id, name) VALUES (1, 1, 'S')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	for range 2 { // the second start changes nothing
		if d, err = Open(ctx, path); err != nil {
			t.Fatal(err)
		}
		var states string
		var people, setlists int
		if err := d.QueryRow(`SELECT (SELECT group_concat(state, '|') FROM (SELECT state FROM gig ORDER BY id)),
			(SELECT count(*) FROM gig_participant), (SELECT count(*) FROM setlist)`).Scan(&states, &people, &setlists); err != nil ||
			states != "cancelled|inquiry|confirmed" || people != 1 || setlists != 1 {
			t.Errorf("%q %d %d %v", states, people, setlists, err)
		}
		d.Close()
	}
	if d, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`UPDATE gig SET state = 'cancelled_band' WHERE id = 1`); err != nil {
		t.Error(err)
	}
	if _, err := d.Exec(`UPDATE gig SET state = 'nonsense' WHERE id = 1`); err == nil {
		t.Error("unknown status accepted")
	}
}
