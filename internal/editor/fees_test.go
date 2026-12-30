package editor

import (
	"context"
	"errors"
	"testing"
)

func shareOf(f *Fee, name string) Share {
	for _, s := range f.Shares {
		if s.Name == name {
			return s
		}
	}
	return Share{}
}

func amountOf(f *Fee, name string) int64 {
	if a := shareOf(f, name).Amount; a != nil {
		return *a
	}
	return -1
}

func TestFeeIsSplit(t *testing.T) {
	ctx := context.Background()
	s := openGigs(t)
	g, err := s.CreateGig(ctx, &GigDetail{Date: "2026-05-01", State: "confirmed", Title: "Street party", Fee: "1000 €"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	hugo := int64(8)
	with(g, 8, AttendanceAbsent)
	g.Substitutes = []Substitute{{PersonID: 7, Role: "bass", ReplacesPersonID: &hugo}}
	if g, err = s.SaveGig(ctx, g.ID, g, true, "test"); err != nil {
		t.Fatal(err)
	}
	fees, err := s.Fees(ctx)
	if err != nil || len(fees) != 1 {
		t.Fatalf("fees: %v %+v", err, fees)
	}
	f := &fees[0]
	if f.Version != 0 || f.Agreed != "1000 €" || !shareOf(f, "Mia").Included || shareOf(f, "Hugo").Included || !shareOf(f, "Tim").Substitute {
		t.Fatalf("not entered yet: %+v", f)
	}
	save := func(newLineup bool) {
		t.Helper()
		saved, err := s.SaveFee(ctx, g.ID, f, newLineup, "test")
		if err != nil {
			t.Fatal(err)
		}
		f = saved
	}
	set := func(name string, amount int64) {
		for i := range f.Shares {
			if x := &f.Shares[i]; x.Name == name {
				x.Included, x.Fixed, x.Amount = true, true, &amount
			}
		}
	}

	// 1000.00 less 100.00 for the band and 150.00 for Tim: the rest among the four who were there.
	f.Amount, f.Band = 100_000, 10_000
	set("Tim", 15_000)
	save(false)
	if amountOf(f, "Mia") != 18_750 || amountOf(f, "Tim") != 15_000 || amountOf(f, "Hugo") != -1 || f.Left != 0 {
		t.Fatalf("split: %+v", f)
	}
	// By hand for one of them: the others share what is left, to the cent.
	set("Mia", 25_000)
	save(false)
	sum := f.Band
	for _, x := range f.Shares {
		if x.Amount != nil {
			sum += *x.Amount
		}
	}
	if amountOf(f, "Ben") != 16_667 || amountOf(f, "Mia") != 25_000 || sum != 100_000 {
		t.Fatalf("by hand: %+v, sum %d", f, sum)
	}
	outdated := *f
	outdated.Version--
	if _, err := s.SaveFee(ctx, g.ID, &outdated, false, "test"); !errors.Is(err, ErrFeeConflict) {
		t.Errorf("outdated: %v", err)
	}
	for _, bad := range []Fee{{Amount: -1}, {Amount: 100, Band: 200}, {Amount: 1, PaidOn: "1.5.2026"}, {Amount: 1, Shares: []Share{{PersonID: 99, Included: true}}}} {
		bad.Version = f.Version
		if _, err := s.SaveFee(ctx, g.ID, &bad, false, "test"); !errors.As(err, new(ValidationError)) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	// A later change to the line-up does not touch the split, but is pointed out.
	if g, err = s.Gig(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	with(g, 2, AttendanceAbsent)
	if g, err = s.SaveGig(ctx, g.ID, g, true, "test"); err != nil {
		t.Fatal(err)
	}
	if f, err = loadFee(ctx, s.db, g.ID); err != nil || !f.LineupChanged || amountOf(f, "Lena") != 16_667 {
		t.Fatalf("line-up changed: %v %+v", err, f)
	}
	save(true)
	if f.LineupChanged || amountOf(f, "Lena") != -1 || amountOf(f, "Mia") != 25_000 || amountOf(f, "Ben") != 25_000 || amountOf(f, "Tim") != 15_000 {
		t.Fatalf("new line-up: %+v", f)
	}

	// The pay of a deleted substitute is kept with the name.
	if err := s.DeletePerson(ctx, 7, "test"); err != nil {
		t.Fatal(err)
	}
	if f, err = loadFee(ctx, s.db, g.ID); err != nil || f.LineupChanged || shareOf(f, "Tim").PersonID != 0 || amountOf(f, "Tim") != 15_000 {
		t.Fatalf("deleted substitute: %v %+v", err, f)
	}
	save(true)
	if amountOf(f, "Tim") != 15_000 || amountOf(f, "Ben") != 25_000 {
		t.Fatalf("saved after that: %+v", f)
	}

	// Everything by hand: what nobody gets is pointed out.
	set("Ben", 1000)
	set("Nora", 1000)
	save(false)
	if f.Left != 48_000 {
		t.Errorf("left: %+v", f)
	}

	if err := s.DeleteGig(ctx, g.ID, "test"); !errors.As(err, new(ValidationError)) {
		t.Errorf("a gig with a fee is kept: %v", err)
	}
	if f, err = s.DeleteFee(ctx, g.ID, f.Version, "test"); err != nil || f.Version != 0 || f.Amount != 0 {
		t.Fatalf("remove: %v %+v", err, f)
	}
	if err := s.DeleteGig(ctx, g.ID, "test"); err != nil {
		t.Error(err)
	}
}

func TestFeesListWhatIsPlayed(t *testing.T) {
	ctx := context.Background()
	s := openGigs(t)
	for _, g := range []GigDetail{{Title: "confirmed", Date: "2026-01-01", State: "confirmed"}, {Title: "inquiry", Date: "2026-01-02", State: "inquiry"},
		{Title: "cancelled", Date: "2026-01-03", State: "cancelled"}, {Title: "cancelled, paid", Date: "2026-01-04", State: "cancelled", Fee: "300"},
		{Title: "band cancelled", Date: "2026-01-05", State: "cancelled_band"}, {Title: "band cancelled, paid", Date: "2026-01-06", State: "cancelled_band", Fee: "300"}, {Title: "no date", State: "confirmed"}} {
		if _, err := s.CreateGig(ctx, &g, "test"); err != nil {
			t.Fatal(err)
		}
	}
	fees, err := s.Fees(ctx)
	if err != nil || len(fees) != 3 || fees[0].Title != "confirmed" || fees[1].Title != "cancelled, paid" || fees[2].Title != "band cancelled, paid" {
		t.Errorf("%v %+v", err, fees)
	}
}
