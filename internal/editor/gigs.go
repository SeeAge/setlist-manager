package editor

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// The gigs of the year. A gig and its setlist share one row in gig and the people in gig_participant, so a change
// on either side is there on the other one at once. Saving one side raises the version of the other, so that an
// editor still open there notices.

var (
	// ErrGigNotFound is returned for unknown gig ids.
	ErrGigNotFound error = msg.New("gig not found").Of(ErrNotFound)
	// ErrGigConflict is returned when the gig was saved elsewhere in the meantime.
	ErrGigConflict = msg.New("someone else has changed the gig in the meantime")
)

// Attendance of a band member at a gig.
const (
	AttendancePresent = "present"
	AttendanceOpen    = "open"   // not known yet; also members the gig does not know, because they joined later
	AttendanceAbsent  = "absent" // for setlists, "open" counts as not present too
	AttendanceSought  = "sought" // absent, a substitute is still being looked for
)

var (
	attendances = []string{AttendancePresent, AttendanceOpen, AttendanceAbsent, AttendanceSought}
	gigStates   = []string{"application", "inquiry", "confirmed", "cancelled", "cancelled_band"}
	approxTimes = []string{"arrive", "soundcheck", "start", "duration"}
)

// Cancelled reports whether a gig does not take place. Who cancelled it, the organizer ("cancelled") or the band
// ("cancelled_band"), is only for information.
func Cancelled(state string) bool { return state == "cancelled" || state == "cancelled_band" }

// instrumentalist is the condition for members who only play: they have a role but none for vocals, and no song names
// them as a singer. Members without any role count as singers.
const instrumentalist = `(EXISTS (SELECT 1 FROM person_role r WHERE r.person_id = p.id)
	AND NOT EXISTS (SELECT 1 FROM person_role r WHERE r.person_id = p.id AND r.role IN ('vocal_f','vocal_m'))
	AND NOT EXISTS (SELECT 1 FROM arrangement_cast_singer cs WHERE cs.person_id = p.id))`

// Attendance tells whether a band member is there.
type Attendance struct {
	PersonID int64  `json:"personId"`
	State    string `json:"state"`
}

// GigDetail is a gig with everything there is to plan.
type GigDetail struct {
	ID                int64        `json:"id"`
	Version           int          `json:"version"`
	State             string       `json:"state"` // see gigStates
	Date              string       `json:"date"`  // YYYY-MM-DD, "" = not fixed yet
	ArriveTime        string       `json:"arriveTime"`
	SoundcheckTime    string       `json:"soundcheckTime"`
	StartTime         string       `json:"startTime"`
	TargetDurationSec int          `json:"targetDurationSec"` // including breaks
	Approx            []string     `json:"approx"`            // which of the times are only approximate, see approxTimes
	Title             string       `json:"title"`
	Venue             string       `json:"venue"`
	Address           string       `json:"address"`
	Lineup            []Attendance `json:"lineup"`
	Substitutes       []Substitute `json:"substitutes"`
	Kind              string       `json:"kind"`
	Audience          string       `json:"audience"`  // "public", "private" or "" = open
	Overnight         string       `json:"overnight"` // "yes", "no" or "" = open
	Organizer         string       `json:"organizer"`
	PA                string       `json:"pa"`
	Equipment         string       `json:"equipment"` // what the band brings along
	Backline          string       `json:"backline"`
	Mixer             string       `json:"mixer"`
	FX                string       `json:"fx"`
	Notes             string       `json:"notes"`
	Fee               string       `json:"fee"` // fee and admission: only for some, see WithoutTerms
	Admission         string       `json:"admission"`
	SetlistID         int64        `json:"setlistId"` // 0 = none yet; read-only
}

// textFields are the plain texts: column, value and maximum length.
func (g *GigDetail) textFields() []struct {
	column string
	value  *string
	max    int
} {
	return []struct {
		column string
		value  *string
		max    int
	}{
		{"title", &g.Title, 200}, {"venue_name", &g.Venue, 100}, {"venue_address", &g.Address, 300}, {"kind", &g.Kind, 100},
		{"audience", &g.Audience, 10}, {"overnight", &g.Overnight, 10}, {"organizer", &g.Organizer, 200}, {"pa", &g.PA, 200},
		{"equipment", &g.Equipment, 200}, {"backline", &g.Backline, 200}, {"mixer", &g.Mixer, 200}, {"fx", &g.FX, 200},
		{"notes", &g.Notes, 5000}, {"fee", &g.Fee, 200}, {"admission", &g.Admission, 200},
		{"arrive_time", &g.ArriveTime, 5}, {"soundcheck_time", &g.SoundcheckTime, 5}, {"start_time", &g.StartTime, 5},
	}
}

// WithoutTerms leaves out what only administrators and users with the right to it may see.
func (g GigDetail) WithoutTerms() GigDetail {
	g.Fee, g.Admission = "", ""
	return g
}

// ForSubstitute keeps what a substitute needs to be there on time: when, where and with whom.
func (g GigDetail) ForSubstitute() GigDetail {
	return GigDetail{ID: g.ID, Version: g.Version, State: g.State, Date: g.Date, ArriveTime: g.ArriveTime, SoundcheckTime: g.SoundcheckTime,
		StartTime: g.StartTime, TargetDurationSec: g.TargetDurationSec, Approx: g.Approx, Title: g.Title, Venue: g.Venue, Address: g.Address,
		Lineup: g.Lineup, Substitutes: g.Substitutes, SetlistID: g.SetlistID}
}

// HasSubstitute reports whether the person is entered as a substitute.
func (g GigDetail) HasSubstitute(person int64) bool {
	return slices.ContainsFunc(g.Substitutes, func(s Substitute) bool { return s.PersonID == person })
}

// Gigs returns all gigs by date, those without a date last.
func (s *Store) Gigs(ctx context.Context) ([]GigDetail, error) { return loadGigs(ctx, s.db, 0) }

// Gig returns one gig.
func (s *Store) Gig(ctx context.Context, id int64) (*GigDetail, error) { return loadGig(ctx, s.db, id) }

func loadGig(ctx context.Context, q queryer, id int64) (*GigDetail, error) {
	if id <= 0 {
		return nil, ErrGigNotFound
	}
	list, err := loadGigs(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrGigNotFound
	}
	return &list[0], nil
}

// loadGigs reads one gig, or all with id 0.
func loadGigs(ctx context.Context, q queryer, id int64) ([]GigDetail, error) {
	columns := []string{}
	for _, f := range new(GigDetail).textFields() {
		columns = append(columns, "COALESCE(g."+f.column+", '')")
	}
	gigs, at := []GigDetail{}, map[int64]int{}
	err := eachRow(ctx, q, `SELECT g.id, g.version, g.state, g.date, COALESCE(g.target_duration_sec, 0), COALESCE(g.approx, ''),
		COALESCE((SELECT max(sl.id) FROM setlist sl WHERE sl.gig_id = g.id), 0), `+strings.Join(columns, ", ")+`
		FROM gig g WHERE ?1 = 0 OR g.id = ?1 ORDER BY g.date = '', g.date, g.start_time, g.id`, []any{id}, func(rows *sql.Rows) error {
		g := GigDetail{Lineup: []Attendance{}, Substitutes: []Substitute{}}
		var approx string
		to := []any{&g.ID, &g.Version, &g.State, &g.Date, &g.TargetDurationSec, &approx, &g.SetlistID}
		for _, f := range g.textFields() {
			to = append(to, f.value)
		}
		if err := rows.Scan(to...); err != nil {
			return err
		}
		g.Approx = splitList(approx)
		at[g.ID] = len(gigs)
		gigs = append(gigs, g)
		return nil
	})
	if err != nil {
		return nil, err
	}

	known := map[[2]int64]bool{}
	err = eachRow(ctx, q, `SELECT gig_id, person_id, is_substitute, COALESCE(role, ''), replaces_person_id, COALESCE(attendance, 'present')
		FROM gig_participant WHERE ?1 = 0 OR gig_id = ?1 ORDER BY rowid`, []any{id}, func(rows *sql.Rows) error {
		var gig, person int64
		var sub bool
		var role, state string
		var replaces sql.NullInt64
		if err := rows.Scan(&gig, &person, &sub, &role, &replaces, &state); err != nil {
			return err
		}
		known[[2]int64{gig, person}] = true
		g := &gigs[at[gig]]
		if !sub {
			g.Lineup = append(g.Lineup, Attendance{person, state})
			return nil
		}
		x := Substitute{PersonID: person, Role: role}
		if replaces.Valid {
			x.ReplacesPersonID = &replaces.Int64
		}
		g.Substitutes = append(g.Substitutes, x)
		return nil
	})
	if err != nil {
		return nil, err
	}
	members, err := activeMembers(ctx, q)
	if err != nil {
		return nil, err
	}
	for i := range gigs {
		for _, m := range members {
			if !known[[2]int64{gigs[i].ID, m}] {
				gigs[i].Lineup = append(gigs[i].Lineup, Attendance{m, AttendanceOpen})
			}
		}
	}
	return gigs, nil
}

func activeMembers(ctx context.Context, q queryer) ([]int64, error) {
	return personIDs(ctx, q, `SELECT p.id FROM person p WHERE p.is_member = 1 AND p.is_active = 1 ORDER BY p.name`)
}

func personIDs(ctx context.Context, q queryer, query string, args ...any) ([]int64, error) {
	ids := []int64{}
	err := eachRow(ctx, q, query, args, func(rows *sql.Rows) error {
		var id int64
		err := rows.Scan(&id)
		ids = append(ids, id)
		return err
	})
	return ids, err
}

// GigPersons returns the people for the names, roles and choices of the gigs.
func (s *Store) GigPersons(ctx context.Context) ([]GigPerson, error) {
	list := []GigPerson{}
	err := eachRow(ctx, s.db, `SELECT p.id, p.name, p.is_member, p.is_active, `+instrumentalist+`,
		COALESCE((SELECT group_concat(role) FROM person_role r WHERE r.person_id = p.id), '')
		FROM person p ORDER BY p.is_member DESC, p.name COLLATE NOCASE`, nil, func(rows *sql.Rows) error {
		var p GigPerson
		var roles string
		err := rows.Scan(&p.ID, &p.Name, &p.IsMember, &p.Active, &p.Instrumentalist, &roles)
		p.Roles = splitList(roles)
		list = append(list, p)
		return err
	})
	return list, err
}

// GigPerson is a person as the gigs need them.
type GigPerson struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	IsMember        bool     `json:"isMember"`
	Active          bool     `json:"active"`
	Instrumentalist bool     `json:"instrumentalist"` // plays, but does not sing
	Roles           []string `json:"roles"`
}

// CreateGig stores a new gig. Without a line-up, all members of the band are there.
func (s *Store) CreateGig(ctx context.Context, g *GigDetail, user string) (*GigDetail, error) {
	if g.State == "" {
		g.State = "inquiry"
	}
	if err := normalizeGig(g); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if len(g.Lineup) == 0 {
		members, err := activeMembers(ctx, tx)
		if err != nil {
			return nil, err
		}
		for _, id := range members {
			g.Lineup = append(g.Lineup, Attendance{id, AttendancePresent})
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO gig(date) VALUES (?)`, g.Date)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if err := writeGig(ctx, tx, id, g); err != nil {
		return nil, err
	}
	if err := logEntity(ctx, tx, "gig", id, "create", user, map[string]any{}); err != nil {
		return nil, err
	}
	created, err := loadGig(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return created, tx.Commit()
}

// SaveGig replaces a gig. g.Version must be the version the client loaded. Without terms, fee and admission stay as
// they are, because the user has not seen them.
func (s *Store) SaveGig(ctx context.Context, id int64, g *GigDetail, terms bool, user string) (*GigDetail, error) {
	if err := normalizeGig(g); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	old, err := loadGig(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if old.Version != g.Version {
		return nil, ErrGigConflict
	}
	if old.SetlistID != 0 && g.Date == "" {
		return nil, invalid("a gig with a setlist needs a date")
	}
	if !terms {
		g.Fee, g.Admission = old.Fee, old.Admission
	}
	if err := writeGig(ctx, tx, id, g); err != nil {
		return nil, err
	}
	saved, err := loadGig(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(shownInSetlist(old), shownInSetlist(saved)) {
		if err := touchSetlists(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if err := logEntity(ctx, tx, "gig", id, "update", user, map[string]any{"version": saved.Version}); err != nil {
		return nil, err
	}
	return saved, tx.Commit()
}

// DeleteGig removes a gig. Its setlist would go with it, so it has to be deleted first, and so has its fee.
func (s *Store) DeleteGig(ctx context.Context, id int64, user string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	g, err := loadGig(ctx, tx, id)
	if err != nil {
		return err
	}
	if g.SetlistID != 0 {
		return invalid("this gig has a setlist; delete the setlist first")
	}
	var split bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM gig_fee WHERE gig_id = ?)`, id).Scan(&split); err != nil {
		return err
	}
	if split {
		return invalid("the fee of this gig is entered; remove it under “Fees” first")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gig WHERE id = ?`, id); err != nil {
		return err
	}
	if err := logEntity(ctx, tx, "gig", id, "delete", user, map[string]any{"date": g.Date, "title": g.Title}); err != nil {
		return err
	}
	return tx.Commit()
}

// shownInSetlist is the part of a gig that its setlist uses, to compare.
func shownInSetlist(g *GigDetail) []byte {
	present := []int64{}
	for _, a := range g.Lineup {
		if a.State == AttendancePresent {
			present = append(present, a.PersonID)
		}
	}
	slices.Sort(present)
	b, _ := json.Marshal([]any{g.Date, g.StartTime, g.Title, g.Venue, g.TargetDurationSec, g.Notes, present, g.Substitutes})
	return b
}

// touchSetlists raises the version of the setlists of a gig.
func touchSetlists(ctx context.Context, tx *sql.Tx, gig int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE setlist SET version = version + 1, updated_at = ? WHERE gig_id = ?`, now(), gig)
	return err
}

// touchGigs raises the version of the gigs and their setlists, so that whoever has them open notices the change.
func touchGigs(ctx context.Context, tx *sql.Tx, gigs []int64) error {
	for _, id := range gigs {
		if _, err := tx.ExecContext(ctx, `UPDATE gig SET version = version + 1 WHERE id = ?`, id); err != nil {
			return err
		}
		if err := touchSetlists(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

func writeGig(ctx context.Context, tx *sql.Tx, id int64, g *GigDetail) error {
	sets := []string{"version = version + 1", "date = ?", "state = ?", "target_duration_sec = ?", "approx = ?"}
	args := []any{g.Date, g.State, nullIfZero(g.TargetDurationSec), nullIfEmpty(strings.Join(g.Approx, ","))}
	for _, f := range g.textFields() {
		sets, args = append(sets, f.column+" = ?"), append(args, nullIfEmpty(*f.value))
	}
	if _, err := tx.ExecContext(ctx, `UPDATE gig SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, id)...); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gig_participant WHERE gig_id = ?`, id); err != nil {
		return err
	}
	for _, a := range g.Lineup {
		if err := setAttendance(ctx, tx, id, a.PersonID, a.State); err != nil {
			return err
		}
	}
	return writeSubstitutes(ctx, tx, id, g.Substitutes)
}

func setAttendance(ctx context.Context, tx *sql.Tx, gigID, personID int64, state string) error {
	var stored any // NULL = present
	if state != AttendancePresent {
		stored = state
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO gig_participant(gig_id, person_id, is_substitute, attendance) VALUES (?, ?, 0, ?)
		ON CONFLICT DO UPDATE SET attendance = excluded.attendance`, gigID, personID, stored)
	return foreignKey(err, "unknown person")
}

func writeSubstitutes(ctx context.Context, tx *sql.Tx, gigID int64, substitutes []Substitute) error {
	for _, sub := range substitutes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO gig_participant(gig_id, person_id, role, is_substitute, replaces_person_id)
			VALUES (?, ?, ?, 1, ?) ON CONFLICT DO UPDATE SET role = excluded.role, is_substitute = 1,
			replaces_person_id = excluded.replaces_person_id, attendance = NULL`,
			gigID, sub.PersonID, sub.Role, sub.ReplacesPersonID); err != nil {
			return foreignKey(err, "unknown substitute")
		}
		if sub.ReplacesPersonID != nil { // found
			if _, err := tx.ExecContext(ctx, `UPDATE gig_participant SET attendance = 'absent' WHERE gig_id = ? AND person_id = ? AND attendance = 'sought'`,
				gigID, *sub.ReplacesPersonID); err != nil {
				return err
			}
		}
	}
	return nil
}

// newAttendance enters the members for a gig that is created together with its setlist: present as given, or everybody.
// Whoever only plays is not part of a setlist and is taken to be there.
func newAttendance(ctx context.Context, tx *sql.Tx, gigID int64, present []int64) error {
	members, err := activeMembers(ctx, tx)
	if err != nil {
		return err
	}
	playing, err := personIDs(ctx, tx, `SELECT p.id FROM person p WHERE `+instrumentalist)
	if err != nil {
		return err
	}
	for _, id := range members {
		state := AttendancePresent
		if present != nil && !slices.Contains(present, id) && !slices.Contains(playing, id) {
			state = AttendanceAbsent
		}
		if err := setAttendance(ctx, tx, gigID, id, state); err != nil {
			return err
		}
	}
	return addPresent(ctx, tx, gigID, present)
}

func addPresent(ctx context.Context, tx *sql.Tx, gigID int64, present []int64) error {
	for _, id := range present {
		if err := setAttendance(ctx, tx, gigID, id, AttendancePresent); err != nil {
			return err
		}
	}
	return nil
}

// updateAttendance takes over who is present from a setlist. It only knows present or not: what else the gig says about
// somebody who is not present stays, and so does everything about members who only play.
func updateAttendance(ctx context.Context, tx *sql.Tx, gigID int64, present []int64) error {
	before, err := personIDs(ctx, tx, `SELECT g.person_id FROM gig_participant g JOIN person p ON p.id = g.person_id
		WHERE g.is_substitute = 0 AND g.attendance IS NULL AND NOT `+instrumentalist+` AND g.gig_id = ?`, gigID)
	if err != nil {
		return err
	}
	for _, id := range before {
		if !slices.Contains(present, id) {
			if err := setAttendance(ctx, tx, gigID, id, AttendanceAbsent); err != nil {
				return err
			}
		}
	}
	playing, err := personIDs(ctx, tx, `SELECT p.id FROM person p WHERE `+instrumentalist)
	if err != nil {
		return err
	}
	return addPresent(ctx, tx, gigID, slices.DeleteFunc(slices.Clone(present), func(id int64) bool { return slices.Contains(playing, id) }))
}

func normalizeGig(g *GigDetail) error {
	for _, f := range g.textFields() {
		*f.value = strings.TrimSpace(*f.value)
		if len([]rune(*f.value)) > f.max {
			return invalid("a text is too long (max. {max} characters)", "max", f.max)
		}
	}
	if !slices.Contains(gigStates, g.State) {
		return invalid("unknown status “{status}”", "status", g.State)
	}
	if g.Date != "" {
		if _, err := time.Parse("2006-01-02", g.Date); err != nil {
			return invalid("the date is missing or invalid (YYYY-MM-DD)")
		}
	}
	for _, clock := range []string{g.ArriveTime, g.SoundcheckTime, g.StartTime} {
		if _, err := time.Parse("15:04", clock); clock != "" && err != nil {
			return invalid("invalid time (HH:MM)")
		}
	}
	if g.TargetDurationSec < 0 || g.TargetDurationSec > 24*3600 {
		return invalid("invalid target length")
	}
	if !slices.Contains([]string{"", "public", "private"}, g.Audience) || !slices.Contains([]string{"", "yes", "no"}, g.Overnight) {
		return invalid("invalid choice")
	}
	g.Approx = slices.DeleteFunc(slices.Clone(g.Approx), func(x string) bool { return !slices.Contains(approxTimes, x) })
	for _, a := range g.Lineup {
		if !slices.Contains(attendances, a.State) {
			return invalid("invalid choice")
		}
	}
	for _, sub := range g.Substitutes {
		if !substituteRoles[sub.Role] {
			return invalid("unknown role “{role}” of a substitute", "role", sub.Role)
		}
	}
	return nil
}
