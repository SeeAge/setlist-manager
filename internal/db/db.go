// Package db opens the SQLite database of the app (schema: datamodel/schema.sql).
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/SeeAge/setlist-manager/datamodel"
	"github.com/SeeAge/setlist-manager/internal/recording"
	_ "modernc.org/sqlite" // pure Go driver, works with CGO_ENABLED=0 (Docker image from scratch)
)

// Open opens or creates the database of a band at path. A new or empty file gets the schema.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	db, err := Connect(path)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("Datenbank %s: %w", path, err)
	}
	return db, nil
}

// Connect opens the SQLite file at path with the settings of the app, without touching its content.
func Connect(path string) (*sql.DB, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	q := url.Values{}
	for _, p := range []string{"foreign_keys(1)", "busy_timeout(5000)", "journal_mode(WAL)"} {
		q.Add("_pragma", p)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// One connection: writes are serialized, and a band has few concurrent users.
	db.SetMaxOpenConns(1)
	return db, nil
}

// gigState is the definition of gig.state. A new status also has to be allowed in databases that have the column already.
const gigState = `TEXT NOT NULL DEFAULT 'confirmed' CHECK (state IN ('application','inquiry','confirmed','cancelled','cancelled_band'))`

func migrate(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='person'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		_, err := db.ExecContext(ctx, datamodel.Schema)
		return err
	}
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS sheet (
			id INTEGER PRIMARY KEY, title TEXT NOT NULL, content_html TEXT NOT NULL,
			page TEXT NOT NULL DEFAULT 'landscape' CHECK (page IN ('landscape','portrait')), song_key TEXT,
			revision INTEGER NOT NULL DEFAULT 1, updated_at TEXT NOT NULL DEFAULT (datetime('now')));
		CREATE TABLE IF NOT EXISTS sheet_image (hash TEXT PRIMARY KEY, mime_type TEXT NOT NULL, data BLOB NOT NULL);
		CREATE TABLE IF NOT EXISTS arrangement_sheet (
			arrangement_id INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
			sheet_id INTEGER NOT NULL REFERENCES sheet(id) ON DELETE CASCADE,
			PRIMARY KEY (arrangement_id, sheet_id));
		CREATE INDEX IF NOT EXISTS ix_arrangement_sheet ON arrangement_sheet(sheet_id);
		CREATE TABLE IF NOT EXISTS arrangement_lyrics (
			arrangement_id INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
			lyrics_id INTEGER NOT NULL REFERENCES lyrics(id) ON DELETE CASCADE,
			position INTEGER NOT NULL DEFAULT 1,
			PRIMARY KEY (arrangement_id, lyrics_id));
		CREATE INDEX IF NOT EXISTS ix_arrangement_lyrics ON arrangement_lyrics(lyrics_id);
		CREATE TABLE IF NOT EXISTS recording (
			arrangement_id INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
			media_file_id INTEGER NOT NULL REFERENCES media_file(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK (kind IN ('original','transposed','live','karaoke','voice')), label TEXT,
			PRIMARY KEY (arrangement_id, media_file_id));
		CREATE INDEX IF NOT EXISTS ix_recording_media ON recording(media_file_id);
		CREATE TABLE IF NOT EXISTS practice_mark (
			id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL,
			arrangement_id INTEGER NOT NULL REFERENCES arrangement(id) ON DELETE CASCADE,
			name TEXT NOT NULL, start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL);
		CREATE INDEX IF NOT EXISTS ix_practice_mark ON practice_mark(arrangement_id);
		CREATE TABLE IF NOT EXISTS trip (
			id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, gig_id INTEGER REFERENCES gig(id) ON DELETE CASCADE,
			date TEXT NOT NULL DEFAULT '', counts INTEGER, via TEXT NOT NULL DEFAULT '' CHECK (via IN ('','there','both')), km REAL);
		CREATE INDEX IF NOT EXISTS ix_trip ON trip(user_id);
		CREATE TABLE IF NOT EXISTS user_person (user_id INTEGER PRIMARY KEY, person_id INTEGER REFERENCES person(id) ON DELETE CASCADE);
		CREATE TABLE IF NOT EXISTS gcal_event (
			event_id TEXT PRIMARY KEY, gig_id INTEGER NOT NULL, gig_created TEXT NOT NULL, part TEXT NOT NULL, calendar_id TEXT NOT NULL,
			hash TEXT NOT NULL, notice TEXT NOT NULL, invited TEXT NOT NULL, gig_date TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS gig_fee (
			gig_id INTEGER PRIMARY KEY REFERENCES gig(id), amount INTEGER NOT NULL, band_amount INTEGER NOT NULL DEFAULT 0,
			paid_on TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', lineup TEXT NOT NULL DEFAULT '', version INTEGER NOT NULL DEFAULT 1);
		CREATE TABLE IF NOT EXISTS gig_fee_share (
			id INTEGER PRIMARY KEY, gig_id INTEGER NOT NULL REFERENCES gig_fee(gig_id) ON DELETE CASCADE,
			person_id INTEGER REFERENCES person(id) ON DELETE SET NULL, name TEXT NOT NULL,
			is_substitute INTEGER NOT NULL DEFAULT 0, is_fixed INTEGER NOT NULL DEFAULT 0, amount INTEGER);
		CREATE INDEX IF NOT EXISTS ix_gig_fee_share ON gig_fee_share(gig_id)`); err != nil {
		return err
	}
	// Databases created by the former import from the Songbase or by older versions before a column existed.
	columns := []struct{ table, column, def string }{
		{"gig_participant", "replaces_person_id", "INTEGER REFERENCES person(id)"},
		{"person", "color", "TEXT"},
		{"person", "print_color", "TEXT"},
		{"person", "email", "TEXT"},
		{"setlist_section", "break_after_sec", "INTEGER NOT NULL DEFAULT 0"},
		{"lyrics", "color_mode", "TEXT NOT NULL DEFAULT 'voices' CHECK (color_mode IN ('voices','persons'))"},
		{"arrangement_cast", "is_duet", "INTEGER NOT NULL DEFAULT 0 CHECK (is_duet IN (0,1))"},
		{"arrangement_cast", "lyrics_id", "INTEGER REFERENCES lyrics(id) ON DELETE SET NULL"},
		{"sheet", "song_key", "TEXT"},
		{"sheet", "is_white", "INTEGER NOT NULL DEFAULT 0 CHECK (is_white IN (0,1))"},
		{"setlist_entry", "skip_change", "INTEGER NOT NULL DEFAULT 0"},
		{"gig", "state", gigState},
		{"trip", "meeting", "TEXT NOT NULL DEFAULT ''"},
		{"gig", "version", "INTEGER NOT NULL DEFAULT 1"},
		{"gig_participant", "attendance", "TEXT CHECK (attendance IN ('open','absent','sought'))"},
	}
	for _, c := range []string{"arrive_time", "soundcheck_time", "approx", "kind", "audience", "overnight", "pa", "equipment", "backline", "mixer", "fx", "fee", "admission"} {
		columns = append(columns, struct{ table, column, def string }{"gig", c, "TEXT"})
	}
	hadAttendance, err := HasColumn(ctx, db, "gig_participant", "attendance")
	if err != nil {
		return err
	}
	for _, c := range columns {
		has, err := HasColumn(ctx, db, c.table, c.column)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.ExecContext(ctx, `ALTER TABLE `+c.table+` ADD COLUMN `+c.column+` `+c.def); err != nil {
				return err
			}
		}
	}
	if err := allowCancelledByBand(ctx, db); err != nil {
		return err
	}
	if !hadAttendance {
		if err := addAbsentSingers(ctx, db); err != nil {
			return err
		}
	}
	if err := moveLinks(ctx, db, "sheet_id", "arrangement_sheet"); err != nil {
		return err
	}
	if err := moveLinks(ctx, db, "lyrics_id", "arrangement_lyrics"); err != nil {
		return err
	}
	if err := addDefaultRecordings(ctx, db); err != nil {
		return err
	}
	if err := fixNumberedTitles(ctx, db); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS app_setting (
		key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at TEXT NOT NULL DEFAULT (datetime('now')))`); err != nil {
		return err
	}
	return seedDuetFlags(ctx, db)
}

// allowCancelledByBand replaces the column gig.state from the time when a gig was just cancelled, no matter by whom.
// SQLite cannot change a CHECK, but a column goes together with its own. Gigs cancelled until now stay "cancelled".
func allowCancelledByBand(ctx context.Context, db *sql.DB) error {
	var done bool
	if err := db.QueryRowContext(ctx, `SELECT sql LIKE '%cancelled_band%' FROM sqlite_master WHERE type = 'table' AND name = 'gig'`).Scan(&done); err != nil || done {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`ALTER TABLE gig ADD COLUMN new_state ` + strings.Replace(gigState, "(state IN", "(new_state IN", 1),
		`UPDATE gig SET new_state = state`,
		`ALTER TABLE gig DROP COLUMN state`,
		`ALTER TABLE gig RENAME COLUMN new_state TO state`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// addAbsentSingers enters who was not ticked as present before absence was stored: the setlist editor offered every
// active singer of the band, so whoever is missing in a gig was not there.
func addAbsentSingers(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO gig_participant(gig_id, person_id, is_substitute, attendance)
		SELECT g.id, p.id, 0, 'absent' FROM gig g JOIN person p ON p.is_member = 1 AND p.is_active = 1
		WHERE EXISTS (SELECT 1 FROM arrangement_cast_singer cs WHERE cs.person_id = p.id)`)
	return err
}

// moveLinks takes over the links from the time when a song had at most one sheet or text (column of arrangement)
// into the table that allows several. The key of those sheets stays open.
func moveLinks(ctx context.Context, db *sql.DB, column, table string) error {
	has, err := HasColumn(ctx, db, "arrangement", column)
	if err != nil || !has {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if column == "lyrics_id" {
		// Until now lyrics named like the old file also applied without a link. As links they stay when others are added.
		if _, err := tx.ExecContext(ctx, `UPDATE arrangement SET lyrics_id = (SELECT min(t.id) FROM lyrics t JOIN media_file m
			ON t.title = replace(m.legacy_ref, '.docx', '') COLLATE NOCASE WHERE m.id = arrangement.lyrics_file_id)
			WHERE lyrics_id IS NULL`); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`INSERT OR IGNORE INTO ` + table + ` (arrangement_id, ` + column + `) SELECT id, ` + column + ` FROM arrangement WHERE ` + column + ` IS NOT NULL`,
		`ALTER TABLE arrangement DROP COLUMN ` + column,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// addDefaultRecordings enters the MP3 of every arrangement as a recording, for databases from the time when a song
// had just one. The kind is guessed from the file name; everything else stays as it is.
func addDefaultRecordings(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT a.id, m.id, COALESCE(m.source_path, m.legacy_ref, '') FROM arrangement a
		JOIN media_file m ON m.id = a.audio_file_id
		WHERE NOT EXISTS (SELECT 1 FROM recording r WHERE r.arrangement_id = a.id AND r.media_file_id = m.id)`)
	if err != nil {
		return err
	}
	type entry struct {
		arrangement, media int64
		path               string
	}
	var list []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.arrangement, &e.media, &e.path); err != nil {
			rows.Close()
			return err
		}
		list = append(list, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range list {
		kind, label := recording.Guess(e.path)
		if _, err := tx.ExecContext(ctx, `INSERT INTO recording(arrangement_id, media_file_id, kind, label) VALUES (?,?,?,NULLIF(?, ''))`,
			e.arrangement, e.media, kind, label); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// fixNumberedTitles repairs works whose title lost its number in the Songbase import, which took " 2" for a
// marker of a duplicate row: "Song 2" by Blur became the work "Song". The stage title kept the number.
// Stage titles follow from the work title since 23.12.2026, so without this the number would be lost on saving.
func fixNumberedTitles(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `UPDATE OR IGNORE song SET title = (SELECT stage_title FROM arrangement WHERE song_id = song.id)
		WHERE (SELECT count(*) FROM arrangement WHERE song_id = song.id) = 1
		  AND EXISTS (SELECT 1 FROM arrangement a WHERE a.song_id = song.id AND COALESCE(a.variant_label, '') = ''
		      AND a.stage_title GLOB '* [0-9]' AND substr(a.stage_title, 1, length(a.stage_title) - 2) = song.title)`)
	return err
}

// seedDuetFlags sets arrangement_cast.is_duet once from the old convention "Duett" in the title or
// variant (casts with at least two singers), so that the title suffix is no longer needed for counting.
// app_setting 'seed.cast_duet' marks the seed as done; later changes in the app are kept.
func seedDuetFlags(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM app_setting WHERE key = 'seed.cast_duet'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM arrangement_cast`).Scan(&n); err != nil || n == 0 {
		return err // nothing imported yet
	}
	if _, err := db.ExecContext(ctx, `UPDATE arrangement_cast SET is_duet = 1
		WHERE singer_mode = 'persons'
		  AND (SELECT count(*) FROM arrangement_cast_singer cs WHERE cs.cast_id = arrangement_cast.id) >= 2
		  AND arrangement_id IN (SELECT id FROM arrangement
		      WHERE stage_title LIKE '%duett%' OR COALESCE(variant_label, '') LIKE '%duett%')`); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO app_setting (key, value) VALUES ('seed.cast_duet', 'true')`)
	return err
}

// HasColumn reports whether a table has a column.
func HasColumn(ctx context.Context, db *sql.DB, table, column string) (bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// LoadDemo fills an empty database with the demo repertoire. A database that already has
// persons (e.g. imported from the Songbase) is left alone.
func LoadDemo(ctx context.Context, db *sql.DB) (bool, error) {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM person`).Scan(&n); err != nil || n > 0 {
		return false, err
	}
	if _, err := db.ExecContext(ctx, datamodel.Demo); err != nil {
		return false, err
	}
	return true, seedDuetFlags(ctx, db)
}

// BandName is the name of the band the database belongs to (app_setting 'band.name'), "" if not set.
func BandName(ctx context.Context, db *sql.DB) (string, error) {
	var name string
	err := db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = 'band.name'`).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strings.TrimSpace(name), err
}

// SetBandName names the band the database belongs to.
func SetBandName(ctx context.Context, db *sql.DB, name string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO app_setting (key, value) VALUES ('band.name', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = datetime('now')`, name)
	return err
}

// MediaFolder is the MP3 folder of the band, relative to the music folder (app_setting 'media.folder');
// "." is the music folder itself, "" none. chosen is false as long as nobody has decided.
func MediaFolder(ctx context.Context, db *sql.DB) (folder string, chosen bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = 'media.folder'`).Scan(&folder)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return folder, err == nil, err
}

// SetMediaFolder chooses the MP3 folder of the band. db is the database or a transaction.
func SetMediaFolder(ctx context.Context, db interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, folder string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO app_setting (key, value) VALUES ('media.folder', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = datetime('now')`, folder)
	return err
}

// InitBand prepares the empty database of a band created in the app. The seeds are for data imported from
// the Songbase; here they would only overwrite what people enter before the next start.
func InitBand(ctx context.Context, db *sql.DB, name string) error {
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO app_setting (key, value) VALUES
		('seed.person_colors', 'true'), ('seed.person_print_colors', 'true'), ('seed.cast_duet', 'true')`); err != nil {
		return err
	}
	return SetBandName(ctx, db, name)
}
