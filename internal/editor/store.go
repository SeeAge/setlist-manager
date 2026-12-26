package editor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

var (
	// ErrNotFound is returned for unknown setlist ids.
	ErrNotFound = msg.New("setlist not found")
	// ErrConflict is returned when someone else saved the setlist in the meantime.
	ErrConflict = msg.New("someone else has changed the setlist in the meantime")
)

// ValidationError is an input error that the user can fix (HTTP 400).
type ValidationError struct{ *msg.Message }

func (e ValidationError) Unwrap() error { return e.Message }

func invalid(text string, params ...any) error { return ValidationError{msg.New(text, params...)} }

// Section kinds, as in the old sheet: Set 1–5, Zugabe, Reserve, "Heute nicht" (parking place).
var sectionKinds = map[string]bool{"set": true, "encore": true, "reserve": true, "excluded": true}

// Substitute roles: instrument, or vocal for a core singer (ReplacesPersonID).
var substituteRoles = map[string]bool{"drums": true, "bass": true, "guitar": true, "keys": true, "vocal": true, "other": true}

// Gig is the event a setlist is made for.
type Gig struct {
	ID                int64  `json:"id"`
	Date              string `json:"date"` // YYYY-MM-DD
	StartTime         string `json:"startTime"`
	Title             string `json:"title"`
	Venue             string `json:"venue"`
	TargetDurationSec int    `json:"targetDurationSec"`
	Notes             string `json:"notes"`
}

// Substitute is a stand-in for one gig.
type Substitute struct {
	PersonID         int64  `json:"personId"`
	Role             string `json:"role"`
	ReplacesPersonID *int64 `json:"replacesPersonId"`
}

// Entry is one song (arrangement) in a section.
type Entry struct {
	ArrangementID int64  `json:"arrangementId"`
	CastID        *int64 `json:"castId"` // nil = chosen automatically by attendance
	IsReserve     bool   `json:"isReserve"`
	Note          string `json:"note"`
	// SkipChange: the automatic guitar change before this song is switched off.
	SkipChange bool `json:"skipChange,omitempty"`
}

// Section is a block of the setlist.
type Section struct {
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Entries []Entry `json:"entries"`
	// BreakAfterSec is the break after this section (0 = none).
	BreakAfterSec int `json:"breakAfterSec"`
}

// Setlist is a gig with its setlist, as the editor loads and saves it.
type Setlist struct {
	ID          int64        `json:"id"`
	Version     int          `json:"version"`
	Name        string       `json:"name"`
	PaddingPct  float64      `json:"paddingPct"`
	GenreFilter string       `json:"genreFilter"`
	Gig         Gig          `json:"gig"`
	Present     []int64      `json:"present"` // members who are there
	Substitutes []Substitute `json:"substitutes"`
	Sections    []Section    `json:"sections"`
	UpdatedAt   string       `json:"updatedAt"`
}

// Summary is the list view.
type Summary struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Date      string `json:"date"`
	Venue     string `json:"venue"`
	SongCount int    `json:"songCount"`
	// DurationSec: songs and fillers in sets and encores without reserve, with the padding (like the editor).
	DurationSec int `json:"durationSec"`
	// Breaks between sets; a break after the last set or encore does not count (like the editor).
	BreakCount int    `json:"breakCount"`
	BreakSec   int    `json:"breakSec"`
	UpdatedAt  string `json:"updatedAt"`
}

// Store reads and writes setlists in SQLite.
type Store struct {
	db   *sql.DB
	undo undoLog      // steps of the Repertoire, see undo.go
	band atomic.Value // string: name of the band, see SetBand
}

// NewStore returns a store on db.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// SetBand tells the store the name of its band, with which the names of the setlists begin.
func (s *Store) SetBand(name string) { s.band.Store(name) }

func (s *Store) bandName() string {
	name, _ := s.band.Load().(string)
	return name
}

// DB returns the database.
func (s *Store) DB() *sql.DB { return s.db }

// StageArrangements returns the arrangements on stage per setlist, each once and in setlist order:
// all sections with their reserve, without "Heute nicht".
func (s *Store) StageArrangements(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT sec.setlist_id, e.arrangement_id FROM setlist_entry e
		JOIN setlist_section sec ON sec.id = e.section_id AND sec.kind <> 'excluded'
		ORDER BY sec.setlist_id, sec.position, e.position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	seen := map[[2]int64]bool{}
	for rows.Next() {
		var k [2]int64
		if err := rows.Scan(&k[0], &k[1]); err != nil {
			return nil, err
		}
		if !seen[k] {
			seen[k] = true
			out[k[0]] = append(out[k[0]], k[1])
		}
	}
	return out, rows.Err()
}

// SubstituteSetlists returns the setlists of the gigs a person is entered in as a substitute.
func (s *Store) SubstituteSetlists(ctx context.Context, personID int64) (map[int64]bool, error) {
	ids := map[int64]bool{}
	err := eachRow(ctx, s.db, `
		SELECT sl.id FROM setlist sl JOIN gig_participant p ON p.gig_id = sl.gig_id
		WHERE p.person_id = ? AND p.is_substitute = 1 AND sl.is_template = 0`, []any{personID}, func(rows *sql.Rows) error {
		var id int64
		err := rows.Scan(&id)
		ids[id] = true
		return err
	})
	return ids, err
}

// List returns all setlists of gigs, newest gig first.
func (s *Store) List(ctx context.Context) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT sl.id, COALESCE(g.date, ''), COALESCE(g.title, ''), COALESCE(g.venue_name, ''), sl.updated_at,
		       (SELECT count(*) FROM setlist_entry e
		          JOIN setlist_section sec ON sec.id = e.section_id
		          JOIN arrangement a ON a.id = e.arrangement_id
		          JOIN song so ON so.id = a.song_id
		        WHERE sec.setlist_id = sl.id AND sec.kind IN ('set','encore') AND e.is_reserve = 0 AND so.kind IN ('song','medley')),
		       sl.duration_padding_pct,
		       (SELECT COALESCE(sum(COALESCE(a.duration_sec, 0)), 0) FROM setlist_entry e
		          JOIN setlist_section sec ON sec.id = e.section_id
		          JOIN arrangement a ON a.id = e.arrangement_id
		        WHERE sec.setlist_id = sl.id AND sec.kind IN ('set','encore') AND e.is_reserve = 0)
		FROM setlist sl LEFT JOIN gig g ON g.id = sl.gig_id
		WHERE sl.is_template = 0
		ORDER BY g.date DESC, sl.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Summary{}
	byID := map[int64]int{}
	for rows.Next() {
		var x Summary
		var pct float64
		var dur int
		var title string
		if err := rows.Scan(&x.ID, &x.Date, &title, &x.Venue, &x.UpdatedAt, &x.SongCount, &pct, &dur); err != nil {
			return nil, err
		}
		x.Name = setlistName(s.bandName(), x.Date, title, x.Venue)
		x.DurationSec = int(math.Round(float64(dur) * (1 + pct/100)))
		byID[x.ID] = len(list)
		list = append(list, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return list, s.addBreaks(ctx, list, byID)
}

// addBreaks counts the breaks after sets and encores that another set or encore follows.
func (s *Store) addBreaks(ctx context.Context, list []Summary, byID map[int64]int) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT setlist_id, break_after_sec FROM setlist_section
		WHERE kind IN ('set','encore') ORDER BY setlist_id, position`)
	if err != nil {
		return err
	}
	defer rows.Close()
	pending := map[int64]int{} // break of the last set seen so far, counted once a further set follows
	for rows.Next() {
		var id int64
		var sec int
		if err := rows.Scan(&id, &sec); err != nil {
			return err
		}
		i, ok := byID[id]
		if !ok {
			continue
		}
		if p := pending[id]; p > 0 {
			list[i].BreakCount++
			list[i].BreakSec += p
		}
		pending[id] = sec
	}
	return rows.Err()
}

// Get loads one setlist.
func (s *Store) Get(ctx context.Context, id int64) (*Setlist, error) {
	sl := &Setlist{ID: id, Present: []int64{}, Substitutes: []Substitute{}, Sections: []Section{}}
	var gigID sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT sl.version, sl.duration_padding_pct, COALESCE(sl.genre_filter, ''), sl.updated_at, sl.gig_id,
		       COALESCE(g.date, ''), COALESCE(g.start_time, ''), COALESCE(g.title, ''), COALESCE(g.venue_name, ''),
		       COALESCE(g.target_duration_sec, 0), COALESCE(g.notes, '')
		FROM setlist sl LEFT JOIN gig g ON g.id = sl.gig_id WHERE sl.id = ?`, id).Scan(
		&sl.Version, &sl.PaddingPct, &sl.GenreFilter, &sl.UpdatedAt, &gigID,
		&sl.Gig.Date, &sl.Gig.StartTime, &sl.Gig.Title, &sl.Gig.Venue, &sl.Gig.TargetDurationSec, &sl.Gig.Notes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sl.Gig.ID = gigID.Int64
	sl.Name = setlistName(s.bandName(), sl.Gig.Date, sl.Gig.Title, sl.Gig.Venue)

	if gigID.Valid {
		rows, err := s.db.QueryContext(ctx, `
			SELECT person_id, is_substitute, COALESCE(role, ''), replaces_person_id
			FROM gig_participant WHERE gig_id = ? AND attendance IS NULL ORDER BY rowid`, gigID.Int64)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var pid int64
			var sub bool
			var role string
			var repl sql.NullInt64
			if err := rows.Scan(&pid, &sub, &role, &repl); err != nil {
				rows.Close()
				return nil, err
			}
			if !sub {
				sl.Present = append(sl.Present, pid)
				continue
			}
			x := Substitute{PersonID: pid, Role: role}
			if repl.Valid {
				x.ReplacesPersonID = &repl.Int64
			}
			sl.Substitutes = append(sl.Substitutes, x)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT sec.id, sec.kind, sec.name, sec.break_after_sec, e.arrangement_id, e.cast_id, COALESCE(e.is_reserve, 0), COALESCE(e.note, ''), COALESCE(e.skip_change, 0)
		FROM setlist_section sec LEFT JOIN setlist_entry e ON e.section_id = sec.id
		WHERE sec.setlist_id = ? ORDER BY sec.position, e.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lastSection := int64(-1)
	for rows.Next() {
		var secID int64
		var breakSec int
		var kind, name, note string
		var arrID, castID sql.NullInt64
		var reserve, skipChange bool
		if err := rows.Scan(&secID, &kind, &name, &breakSec, &arrID, &castID, &reserve, &note, &skipChange); err != nil {
			return nil, err
		}
		if secID != lastSection {
			sl.Sections = append(sl.Sections, Section{Kind: kind, Name: name, Entries: []Entry{}, BreakAfterSec: breakSec})
			lastSection = secID
		}
		if !arrID.Valid {
			continue
		}
		e := Entry{ArrangementID: arrID.Int64, IsReserve: reserve, Note: note, SkipChange: skipChange}
		if castID.Valid {
			e.CastID = &castID.Int64
		}
		sec := &sl.Sections[len(sl.Sections)-1]
		sec.Entries = append(sec.Entries, e)
	}
	ParkExcludedLast(sl.Sections)
	return sl, rows.Err()
}

// ParkExcludedLast moves "Heute nicht" (kind excluded) behind all other sections, so a reserve
// block always comes before it. Older setlists may be stored the other way round.
func ParkExcludedLast(sections []Section) {
	sort.SliceStable(sections, func(i, j int) bool {
		return sections[i].Kind != "excluded" && sections[j].Kind == "excluded"
	})
}

// DefaultSections are the blocks of a new setlist.
// Two sets, encore and "Heute nicht" (not today) as a parking area; more with a button.
func DefaultSections() []Section {
	return []Section{
		{Kind: "set", Name: "Set 1", Entries: []Entry{}},
		{Kind: "set", Name: "Set 2", Entries: []Entry{}},
		{Kind: "encore", Name: "Zugabe", Entries: []Entry{}},
		{Kind: "excluded", Name: "Heute nicht", Entries: []Entry{}},
	}
}

// Create stores a new setlist. With sl.Gig.ID it belongs to that gig and takes everything about the gig from there,
// otherwise the gig is new too; missing attendance then means the whole band is present.
func (s *Store) Create(ctx context.Context, sl *Setlist, user string) (int64, error) {
	gigID := sl.Gig.ID
	if gigID != 0 {
		g, err := s.Gig(ctx, gigID)
		if err != nil {
			return 0, err
		}
		if g.SetlistID != 0 {
			return 0, invalid("this gig already has a setlist")
		}
		if g.Date == "" {
			return 0, invalid("a gig with a setlist needs a date")
		}
		sl.Gig = Gig{ID: gigID, Date: g.Date, StartTime: g.StartTime, Title: g.Title, Venue: g.Venue}
	}
	if len(sl.Sections) == 0 {
		sl.Sections = DefaultSections()
	}
	if err := normalize(sl); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if gigID == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO gig(date, start_time, title, venue_name, target_duration_sec, notes)
			VALUES (?, ?, ?, ?, ?, ?)`, sl.Gig.Date, nullIfEmpty(sl.Gig.StartTime), nullIfEmpty(sl.Gig.Title),
			nullIfEmpty(sl.Gig.Venue), nullIfZero(sl.Gig.TargetDurationSec), nullIfEmpty(sl.Gig.Notes))
		if err != nil {
			return 0, err
		}
		gigID, _ = res.LastInsertId()
		if err := newAttendance(ctx, tx, gigID, sl.Present); err != nil {
			return 0, err
		}
		if err := writeSubstitutes(ctx, tx, gigID, sl.Substitutes); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO setlist(gig_id, name, genre_filter, duration_padding_pct, updated_at)
		VALUES (?, ?, ?, ?, ?)`, gigID, setlistName(s.bandName(), sl.Gig.Date, sl.Gig.Title, sl.Gig.Venue), nullIfEmpty(sl.GenreFilter), sl.PaddingPct, now())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if err := writeSections(ctx, tx, id, sl); err != nil {
		return 0, err
	}
	if err := logChange(ctx, tx, id, "create", user, 1); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Save replaces gig data, attendance and all sections of a setlist. version must be the
// version the client loaded; otherwise ErrConflict (someone else saved in between).
func (s *Store) Save(ctx context.Context, id int64, sl *Setlist, user string) (int, error) {
	if err := normalize(sl); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var version int
	var gigID sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT version, gig_id FROM setlist WHERE id = ?`, id).Scan(&version, &gigID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if version != sl.Version {
		return 0, ErrConflict
	}
	if !gigID.Valid {
		res, err := tx.ExecContext(ctx, `INSERT INTO gig(date) VALUES (?)`, sl.Gig.Date)
		if err != nil {
			return 0, err
		}
		gigID.Int64, _ = res.LastInsertId()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE gig SET date = ?, start_time = ?, title = ?, venue_name = ?,
		target_duration_sec = ?, notes = ?, version = version + 1 WHERE id = ?`, sl.Gig.Date, nullIfEmpty(sl.Gig.StartTime),
		nullIfEmpty(sl.Gig.Title), nullIfEmpty(sl.Gig.Venue), nullIfZero(sl.Gig.TargetDurationSec),
		nullIfEmpty(sl.Gig.Notes), gigID.Int64); err != nil {
		return 0, err
	}
	version++
	if _, err := tx.ExecContext(ctx, `UPDATE setlist SET gig_id = ?, genre_filter = ?, duration_padding_pct = ?,
		version = ?, updated_at = ? WHERE id = ?`, gigID.Int64, nullIfEmpty(sl.GenreFilter), sl.PaddingPct,
		version, now(), id); err != nil {
		return 0, err
	}
	for _, q := range []string{
		`DELETE FROM setlist_section WHERE setlist_id = ?`, // entries cascade
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gig_participant WHERE gig_id = ? AND is_substitute = 1`, gigID.Int64); err != nil {
		return 0, err
	}
	if err := updateAttendance(ctx, tx, gigID.Int64, sl.Present); err != nil {
		return 0, err
	}
	if err := writeSubstitutes(ctx, tx, gigID.Int64, sl.Substitutes); err != nil {
		return 0, err
	}
	if err := writeSections(ctx, tx, id, sl); err != nil {
		return 0, err
	}
	if err := logChange(ctx, tx, id, "update", user, version); err != nil {
		return 0, err
	}
	return version, tx.Commit()
}

// Delete removes a setlist. Its gig stays in the list of gigs.
func (s *Store) Delete(ctx context.Context, id int64, user string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM setlist WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := logChange(ctx, tx, id, "delete", user, 0); err != nil {
		return err
	}
	return tx.Commit()
}

func writeSections(ctx context.Context, tx *sql.Tx, setlistID int64, sl *Setlist) error {
	for i, sec := range sl.Sections {
		res, err := tx.ExecContext(ctx, `INSERT INTO setlist_section(setlist_id, position, kind, name, break_after_sec) VALUES (?, ?, ?, ?, ?)`,
			setlistID, i+1, sec.Kind, sec.Name, sec.BreakAfterSec)
		if err != nil {
			return err
		}
		secID, _ := res.LastInsertId()
		for j, e := range sec.Entries {
			if _, err := tx.ExecContext(ctx, `INSERT INTO setlist_entry(section_id, position, arrangement_id, cast_id, is_reserve, note, skip_change)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, secID, j+1, e.ArrangementID, e.CastID, e.IsReserve, nullIfEmpty(e.Note), e.SkipChange); err != nil {
				return foreignKey(err, "unknown song or singers")
			}
		}
	}
	return nil
}

func normalize(sl *Setlist) error {
	if _, err := time.Parse("2006-01-02", sl.Gig.Date); err != nil {
		return invalid("the date is missing or invalid (YYYY-MM-DD)")
	}
	if sl.Gig.StartTime != "" {
		if _, err := time.Parse("15:04", sl.Gig.StartTime); err != nil {
			return invalid("invalid start time (HH:MM)")
		}
	}
	if sl.PaddingPct < 0 || sl.PaddingPct > 100 {
		return invalid("the padding must be between 0 and 100%")
	}
	if sl.Gig.TargetDurationSec < 0 || sl.Gig.TargetDurationSec > 24*3600 {
		return invalid("invalid target length")
	}
	if len(sl.Sections) > 50 {
		return invalid("too many sections")
	}
	for i := range sl.Sections {
		sec := &sl.Sections[i]
		sec.Name = strings.TrimSpace(sec.Name)
		if !sectionKinds[sec.Kind] {
			return invalid("unknown type of section “{kind}”", "kind", sec.Kind)
		}
		if sec.Name == "" {
			return invalid("section {n} has no name", "n", i+1)
		}
		if sec.BreakAfterSec < 0 || sec.BreakAfterSec > 4*3600 {
			return invalid("invalid break after {section} (0 to 240 minutes)", "section", sec.Name)
		}
		if len(sec.Entries) > 500 {
			return invalid("too many songs in {section}", "section", sec.Name)
		}
	}
	for _, sub := range sl.Substitutes {
		if !substituteRoles[sub.Role] {
			return invalid("unknown role “{role}” of a substitute", "role", sub.Role)
		}
	}
	return nil
}

func logChange(ctx context.Context, tx *sql.Tx, id int64, action, user string, version int) error {
	diff, _ := json.Marshal(map[string]any{"by": user, "version": version})
	_, err := tx.ExecContext(ctx, `INSERT INTO change_log(entity, entity_id, action, diff_json) VALUES ('setlist', ?, ?, ?)`,
		id, action, string(diff))
	return err
}

func foreignKey(err error, text string, params ...any) error {
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return invalid(text, params...)
	}
	return err
}

// setlistName names a setlist after its band and gig: "band - YY-MM-DD - occasion venue". What is missing is left out,
// and so is a venue that the occasion already contains ("Christmas market Springfield").
func setlistName(band, date, occasion, venue string) string {
	var parts []string
	if band != "" {
		parts = append(parts, band)
	}
	if t, err := time.Parse(time.DateOnly, date); err == nil {
		parts = append(parts, t.Format("06-01-02"))
	}
	words := func(text string) string { return " " + strings.ToLower(strings.Join(strings.Fields(text), " ")) + " " }
	if strings.Contains(words(occasion), words(venue)) {
		venue = ""
	}
	if place := strings.TrimSpace(strings.TrimSpace(occasion) + " " + strings.TrimSpace(venue)); place != "" {
		parts = append(parts, place)
	}
	return strings.Join(parts, " - ")
}

func now() string { return time.Now().UTC().Format("2006-01-02 15:04:05") }

func nullIfEmpty(s string) any {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return s
}

func nullIfZero(n int) any {
	if n == 0 {
		return nil
	}
	return n
}
