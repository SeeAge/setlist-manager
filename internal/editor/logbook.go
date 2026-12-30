package editor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// The part of the mileage log that belongs to a band: which person a user is, what the user has changed about a trip,
// and where the band rehearses. The trips themselves are not stored, they follow from the gigs and the calendar.

// Ways to a gig by way of the rehearsal room.
const (
	ViaNot   = ""
	ViaThere = "there" // on the way to the gig
	ViaBoth  = "both"  // on the way back, too
)

const (
	maxTripKM  = 10000
	maxAddress = 300
	maxWords   = 100
)

// Trip is what a user has changed about a trip.
type Trip struct {
	GigID   int64    `json:"gigId"`   // 0 = to a rehearsal or meeting
	Date    string   `json:"date"`    // of the rehearsal or meeting
	Meeting string   `json:"meeting"` // when the meeting starts ("19:00" or AllDay), "" = no meeting
	Counts  *bool    `json:"counts"`
	Via     string   `json:"via"`
	KM      *float64 `json:"km"` // there and back, nil = calculated
}

// AllDay stands for the start of a meeting without a time.
const AllDay = "all-day"

// Rehearsal is where a band rehearses and how its rehearsals and meetings are recognized in the calendar.
type Rehearsal struct {
	Address  string `json:"address"`
	Words    string `json:"words"` // separated by commas, "" = the usual ones
	Meetings string `json:"meetings"`
}

const rehearsalKey = "rehearsal"

// Rehearsal returns where the band rehearses.
func (s *Store) Rehearsal(ctx context.Context) (Rehearsal, error) {
	var r Rehearsal
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, rehearsalKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal([]byte(raw), &r)
}

// SetRehearsal stores where the band rehearses.
func (s *Store) SetRehearsal(ctx context.Context, r Rehearsal) error {
	for _, text := range []*string{&r.Address, &r.Words, &r.Meetings} {
		*text = strings.Join(strings.Fields(*text), " ")
	}
	if utf8.RuneCountInString(r.Address) > maxAddress {
		return invalid("a text is too long (max. {max} characters)", "max", maxAddress)
	}
	if max(utf8.RuneCountInString(r.Words), utf8.RuneCountInString(r.Meetings)) > maxWords {
		return invalid("a text is too long (max. {max} characters)", "max", maxWords)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = datetime('now')`, rehearsalKey, string(raw))
	return err
}

// Trips returns what the user has changed about trips.
func (s *Store) Trips(ctx context.Context, user int64) ([]Trip, error) {
	list := []Trip{}
	err := eachRow(ctx, s.db, `SELECT COALESCE(gig_id, 0), date, meeting, counts, via, km FROM trip WHERE user_id = ?`, []any{user}, func(rows *sql.Rows) error {
		var t Trip
		err := rows.Scan(&t.GigID, &t.Date, &t.Meeting, &t.Counts, &t.Via, &t.KM)
		list = append(list, t)
		return err
	})
	return list, err
}

// SetTrip stores what the user has changed about a trip, replacing what was there.
func (s *Store) SetTrip(ctx context.Context, user int64, t Trip) error {
	switch t.Via {
	case ViaNot, ViaThere, ViaBoth:
	default:
		return invalid("invalid choice")
	}
	if t.KM != nil && !(*t.KM >= 0 && *t.KM <= maxTripKM) {
		return invalid("a trip has between 0 and {max} km", "max", maxTripKM)
	}
	var gig any
	if t.GigID != 0 {
		gig, t.Date, t.Meeting = t.GigID, "", ""
	} else {
		if _, err := time.Parse(time.DateOnly, t.Date); err != nil {
			return invalid("the date is missing or invalid (YYYY-MM-DD)")
		}
		if _, err := time.Parse("15:04", t.Meeting); err != nil && t.Meeting != "" && t.Meeting != AllDay {
			return invalid("invalid choice")
		}
		t.Via = ViaNot
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM trip WHERE user_id = ? AND gig_id IS ? AND date = ? AND meeting = ?`, user, gig, t.Date, t.Meeting); err != nil {
		return err
	}
	if t.Counts != nil || t.Via != ViaNot || t.KM != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO trip(user_id, gig_id, date, meeting, counts, via, km) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			user, gig, t.Date, t.Meeting, t.Counts, t.Via, t.KM); err != nil {
			if strings.Contains(err.Error(), "FOREIGN KEY") {
				return ErrGigNotFound
			}
			return err
		}
	}
	return tx.Commit()
}

// UserPerson returns which person of the band the user has chosen to be, 0 = none; chosen is false if the user has not said.
func (s *Store) UserPerson(ctx context.Context, user int64) (person int64, chosen bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(person_id, 0) FROM user_person WHERE user_id = ?`, user).Scan(&person)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return person, err == nil, err
}

// SetUserPerson stores which person of the band the user is, 0 = not in this band.
func (s *Store) SetUserPerson(ctx context.Context, user, person int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO user_person(user_id, person_id) VALUES (?, NULLIF(?, 0))
		ON CONFLICT(user_id) DO UPDATE SET person_id = excluded.person_id`, user, person)
	return foreignKey(err, "unknown person")
}

// DeleteLogbookOf removes the mileage log of a deleted user: the ID may be given to somebody else later.
func (s *Store) DeleteLogbookOf(ctx context.Context, user int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trip WHERE user_id = ?`, user)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `DELETE FROM user_person WHERE user_id = ?`, user)
	}
	return err
}
