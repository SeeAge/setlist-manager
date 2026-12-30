package editor

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// What the band was paid for its gigs and how it was split: the band and the substitutes get their part first, the rest
// is shared equally by the members who were there, unless somebody's part is entered by hand. All amounts are in cents.
// The split is stored as it is, so that a later change to the line-up does not change the figures of a past year.

// ErrFeeConflict is returned when the fee was saved elsewhere in the meantime.
var ErrFeeConflict = msg.New("someone else has changed this fee in the meantime")

const maxFee = 1_000_000_000 // cents

// Fee is the fee of a gig with its split.
type Fee struct {
	GigID int64  `json:"gigId"`
	Date  string `json:"date"`
	Title string `json:"title"`
	Venue string `json:"venue"`
	State string `json:"state"`
	// Agreed is the free text of the gig, a note for whoever enters the amount.
	Agreed string `json:"agreed"`

	Version int     `json:"version"` // 0 = not entered yet; the shares are then who would get something
	Amount  int64   `json:"amount"`
	Band    int64   `json:"band"`
	PaidOn  string  `json:"paidOn"` // YYYY-MM-DD, "" = the day of the gig counts
	Note    string  `json:"note"`
	Shares  []Share `json:"shares"`
	// Left is what nobody gets, because all shares are entered by hand. Read-only.
	Left int64 `json:"left"`
	// Lineup is who was there when the fee was split, see lineupKey. Saving LineupNow in its place says that the split is
	// right although the line-up has changed. LineupNow and LineupChanged are read-only.
	Lineup        string `json:"lineup"`
	LineupNow     string `json:"lineupNow"`
	LineupChanged bool   `json:"lineupChanged"`
}

// Share is the part of one person.
type Share struct {
	PersonID   int64  `json:"personId"` // 0 = deleted since
	Name       string `json:"name"`
	Substitute bool   `json:"substitute"`
	Included   bool   `json:"included"` // gets something; substitutes always
	Fixed      bool   `json:"fixed"`    // entered by hand, otherwise an equal part of the rest
	Amount     *int64 `json:"amount"`   // nil = pay of a substitute not entered yet, or not included
}

// Fees returns the gigs with a date that were or will be played, and everything with a fee entered, by date.
func (s *Store) Fees(ctx context.Context) ([]Fee, error) { return loadFees(ctx, s.db, 0) }

func loadFee(ctx context.Context, q queryer, gig int64) (*Fee, error) {
	list, err := loadFees(ctx, q, gig)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrGigNotFound
	}
	return &list[0], nil
}

// loadFees reads the fee of one gig, whatever its status, or with id 0 all that belong into the overview.
func loadFees(ctx context.Context, q queryer, id int64) ([]Fee, error) {
	gigs, err := loadGigs(ctx, q, id)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	if err := eachRow(ctx, q, `SELECT id, name FROM person`, nil, func(rows *sql.Rows) error {
		var id int64
		var name string
		err := rows.Scan(&id, &name)
		names[id] = name
		return err
	}); err != nil {
		return nil, err
	}
	saved := map[int64]*Fee{}
	if err := eachRow(ctx, q, `SELECT gig_id, version, amount, band_amount, paid_on, note, lineup FROM gig_fee WHERE ?1 = 0 OR gig_id = ?1`, []any{id},
		func(rows *sql.Rows) error {
			var f Fee
			err := rows.Scan(&f.GigID, &f.Version, &f.Amount, &f.Band, &f.PaidOn, &f.Note, &f.Lineup)
			saved[f.GigID] = &f
			return err
		}); err != nil {
		return nil, err
	}
	if err := eachRow(ctx, q, `SELECT gig_id, COALESCE(person_id, 0), name, is_substitute, is_fixed, amount FROM gig_fee_share
		WHERE ?1 = 0 OR gig_id = ?1 ORDER BY id`, []any{id}, func(rows *sql.Rows) error {
		var gig int64
		s := Share{Included: true}
		if err := rows.Scan(&gig, &s.PersonID, &s.Name, &s.Substitute, &s.Fixed, &s.Amount); err != nil {
			return err
		}
		if name, ok := names[s.PersonID]; ok {
			s.Name = name
		}
		saved[gig].Shares = append(saved[gig].Shares, s)
		return nil
	}); err != nil {
		return nil, err
	}

	fees := []Fee{}
	for i := range gigs {
		g := &gigs[i]
		f := saved[g.ID]
		if id == 0 && f == nil && (g.Date == "" || (g.State != "confirmed" && (g.State != "cancelled" || g.Fee == ""))) {
			continue // a cancelled gig may still be paid for
		}
		if f == nil {
			f = &Fee{GigID: g.ID, Shares: whoWasThere(g)}
		} else {
			f.LineupChanged = lineupChanged(f.Lineup, g, names)
			f.Left = f.Amount - f.Band
			for _, s := range f.Shares {
				if s.Amount != nil {
					f.Left -= *s.Amount
				}
			}
		}
		f.Date, f.Title, f.Venue, f.State, f.Agreed, f.LineupNow = g.Date, g.Title, g.Venue, g.State, g.Fee, lineupKey(g)
		// Everybody else of the band can still be added.
		for _, a := range g.Lineup {
			if !slices.ContainsFunc(f.Shares, func(s Share) bool { return s.PersonID == a.PersonID }) {
				f.Shares = append(f.Shares, Share{PersonID: a.PersonID})
			}
		}
		for i := range f.Shares {
			if s := &f.Shares[i]; s.Name == "" {
				s.Name = names[s.PersonID]
			}
		}
		slices.SortStableFunc(f.Shares, func(a, b Share) int {
			if a.Substitute != b.Substitute {
				if a.Substitute {
					return 1
				}
				return -1
			}
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		fees = append(fees, *f)
	}
	return fees, nil
}

// whoWasThere is the split to begin with: the members who are there share, the substitutes get what is entered.
func whoWasThere(g *GigDetail) []Share {
	shares := []Share{}
	for _, a := range g.Lineup {
		if a.State == AttendancePresent {
			shares = append(shares, Share{PersonID: a.PersonID, Included: true})
		}
	}
	for _, s := range g.Substitutes {
		shares = append(shares, Share{PersonID: s.PersonID, Substitute: true, Included: true, Fixed: true})
	}
	return shares
}

// lineupKey is who is there, as stored with the split: "1,2,-7", substitutes negative.
func lineupKey(g *GigDetail) string {
	ids := []string{}
	for _, s := range whoWasThere(g) {
		id := s.PersonID
		if s.Substitute {
			id = -id
		}
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}

// lineupChanged compares with the line-up at the time of the split. Somebody deleted since does not count.
func lineupChanged(then string, g *GigDetail, names map[int64]string) bool {
	kept := slices.DeleteFunc(splitList(then), func(x string) bool {
		id, _ := strconv.ParseInt(strings.TrimPrefix(x, "-"), 10, 64)
		_, exists := names[id]
		return !exists
	})
	return strings.Join(kept, ",") != lineupKey(g)
}

// SaveFee stores the fee of a gig and shares out the rest. f.Version must be the version the client loaded. With
// newLineup the shares are taken from the line-up of the gig; what is entered by hand for somebody still there stays,
// and so does the pay of substitutes who are deleted by now.
func (s *Store) SaveFee(ctx context.Context, gig int64, f *Fee, newLineup bool, user string) (*Fee, error) {
	f.Note = strings.TrimSpace(f.Note)
	if len([]rune(f.Note)) > 1000 || len(f.Lineup) > 1000 {
		return nil, invalid("a text is too long (max. {max} characters)", "max", 1000)
	}
	if f.PaidOn != "" {
		if _, err := time.Parse(time.DateOnly, f.PaidOn); err != nil {
			return nil, invalid("the date is missing or invalid (YYYY-MM-DD)")
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	old, err := loadFee(ctx, tx, gig)
	if err != nil {
		return nil, err
	}
	if old.Version != f.Version {
		return nil, ErrFeeConflict
	}
	g, err := loadGig(ctx, tx, gig)
	if err != nil {
		return nil, err
	}
	shares := f.Shares
	if newLineup || f.Lineup == "" {
		f.Lineup = lineupKey(g)
	}
	if newLineup {
		shares = whoWasThere(g)
		for i := range shares {
			for _, was := range f.Shares {
				if was.PersonID == shares[i].PersonID && was.Substitute == shares[i].Substitute && was.Included && was.Fixed {
					shares[i] = was
				}
			}
		}
		for _, was := range f.Shares {
			if was.PersonID == 0 {
				shares = append(shares, was)
			}
		}
	}
	if shares, err = splitFee(f.Amount, f.Band, shares); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO gig_fee(gig_id, amount, band_amount, paid_on, note, lineup) VALUES (?1, ?2, ?3, ?4, ?5, ?6)
		ON CONFLICT DO UPDATE SET amount = ?2, band_amount = ?3, paid_on = ?4, note = ?5, lineup = ?6, version = version + 1`,
		gig, f.Amount, f.Band, f.PaidOn, f.Note, f.Lineup); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gig_fee_share WHERE gig_id = ?`, gig); err != nil {
		return nil, err
	}
	for _, x := range shares {
		// The name comes from the people, or from the split so far if the person is deleted.
		i := slices.IndexFunc(old.Shares, func(o Share) bool { return o.PersonID == x.PersonID && (x.PersonID != 0 || o.Name == x.Name) })
		if i >= 0 {
			x.Name = old.Shares[i].Name
		} else if err := tx.QueryRowContext(ctx, `SELECT name FROM person WHERE id = ?`, x.PersonID).Scan(&x.Name); err != nil {
			return nil, invalid("unknown person")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO gig_fee_share(gig_id, person_id, name, is_substitute, is_fixed, amount) VALUES (?, ?, ?, ?, ?, ?)`,
			gig, nullIfZero(int(x.PersonID)), x.Name, x.Substitute, x.Fixed, x.Amount); err != nil {
			return nil, err
		}
	}
	if err := logEntity(ctx, tx, "gig_fee", gig, "update", user, map[string]any{"amount": f.Amount, "band": f.Band}); err != nil {
		return nil, err
	}
	saved, err := loadFee(ctx, tx, gig)
	if err != nil {
		return nil, err
	}
	return saved, tx.Commit()
}

// splitFee returns the shares of those who get something, with the rest in equal parts. Cents that cannot be divided go
// to the first ones, so that the sum is exact.
func splitFee(amount, band int64, shares []Share) ([]Share, error) {
	valid := func(x int64) bool { return x >= 0 && x <= maxFee }
	if !valid(amount) || !valid(band) {
		return nil, invalid("invalid amount")
	}
	rest, equal := amount-band, int64(0)
	out := []Share{}
	seen := map[int64]bool{}
	for _, s := range shares {
		if !s.Included && !s.Substitute {
			continue
		}
		if s.PersonID != 0 && seen[s.PersonID] {
			return nil, invalid("invalid choice")
		}
		seen[s.PersonID] = true
		s.Included, s.Fixed = true, s.Fixed || s.Substitute
		switch {
		case !s.Fixed:
			equal++
		case s.Amount == nil && !s.Substitute:
			return nil, invalid("invalid amount")
		case s.Amount != nil:
			if !valid(*s.Amount) {
				return nil, invalid("invalid amount")
			}
			rest -= *s.Amount
		}
		out = append(out, s)
	}
	if rest < 0 {
		return nil, invalid("the parts add up to more than the fee")
	}
	n := int64(0)
	for i := range out {
		if out[i].Fixed {
			continue
		}
		part := rest / equal
		if n < rest%equal {
			part++
		}
		n++
		out[i].Amount = &part
	}
	return out, nil
}

// DeleteFee removes the fee of a gig with its split and returns the gig as not entered yet.
func (s *Store) DeleteFee(ctx context.Context, gig int64, version int, user string) (*Fee, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	old, err := loadFee(ctx, tx, gig)
	if err != nil {
		return nil, err
	}
	if old.Version != version {
		return nil, ErrFeeConflict
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gig_fee WHERE gig_id = ?`, gig); err != nil {
		return nil, err
	}
	if err := logEntity(ctx, tx, "gig_fee", gig, "delete", user, map[string]any{"amount": old.Amount, "band": old.Band}); err != nil {
		return nil, err
	}
	f, err := loadFee(ctx, tx, gig)
	if err != nil {
		return nil, err
	}
	return f, tx.Commit()
}
