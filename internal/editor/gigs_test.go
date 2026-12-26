package editor

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// openGigs is the demo with a bass player of the band (8) who does not sing.
func openGigs(t *testing.T) *Store {
	t.Helper()
	d := openDemo(t)
	for _, q := range []string{`INSERT INTO person(id,name,is_member) VALUES (8,'Hugo',1)`, `INSERT INTO person_role VALUES (8,'bass')`} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return NewStore(d)
}

func state(g *GigDetail, person int64) string {
	for _, a := range g.Lineup {
		if a.PersonID == person {
			return a.State
		}
	}
	return ""
}

func with(g *GigDetail, person int64, state string) {
	for i := range g.Lineup {
		if g.Lineup[i].PersonID == person {
			g.Lineup[i].State = state
		}
	}
}

func TestGigAndSetlistShareTheirData(t *testing.T) {
	ctx := context.Background()
	s := openGigs(t)
	g, err := s.CreateGig(ctx, &GigDetail{Date: "2027-05-01", StartTime: "20:00", Title: "Street party", Venue: "Berlin", TargetDurationSec: 3 * 3600,
		Approx: []string{"start", "nonsense"}, PA: "own", Fee: "secret"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if g.State != "inquiry" || state(g, 1) != "present" || state(g, 8) != "present" || state(g, 5) != "" || !slices.Equal(g.Approx, []string{"start"}) {
		t.Fatalf("new gig: %+v", g)
	}
	// Mia (1) is missing and Paula (5) sings for her, Lena (2) does not know yet, a substitute for Hugo (8) is sought.
	with(g, 1, AttendanceSought)
	with(g, 2, AttendanceOpen)
	with(g, 8, AttendanceSought)
	mia := int64(1)
	g.Substitutes = []Substitute{{PersonID: 5, Role: "vocal", ReplacesPersonID: &mia}}
	if g, err = s.SaveGig(ctx, g.ID, g, true, "test"); err != nil {
		t.Fatal(err)
	}
	if state(g, 1) != "absent" || state(g, 2) != "open" || state(g, 8) != "sought" {
		t.Fatalf("saved line-up: %+v", g.Lineup)
	}

	id, err := s.Create(ctx, &Setlist{Gig: Gig{ID: g.ID, Date: "2020-01-01", Venue: "elsewhere"}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	sl, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(sl.Present)
	if sl.Name != "27-05-01 - Street party Berlin" || sl.Gig.Date != "2027-05-01" || sl.Gig.TargetDurationSec != 3*3600 || !slices.Equal(sl.Present, []int64{3, 4}) ||
		len(sl.Substitutes) != 1 {
		t.Fatalf("setlist of the gig: %+v", sl)
	}
	if _, err := s.Create(ctx, &Setlist{Gig: Gig{ID: g.ID}}, "test"); err == nil {
		t.Error("second setlist for the same gig")
	}

	// From the setlist to the gig: Mia comes after all, Nora (3) does not. What the setlist does not know stays.
	sl.Present, sl.Gig.StartTime = []int64{1, 4}, "21:00"
	if sl.Version, err = s.Save(ctx, id, sl, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Gig(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state(got, 1) != "present" || state(got, 2) != "open" || state(got, 3) != "absent" || state(got, 8) != "sought" ||
		got.StartTime != "21:00" || got.PA != "own" || got.Fee != "secret" || got.SetlistID != id {
		t.Fatalf("gig after saving the setlist: %+v", got)
	}
	if _, err := s.SaveGig(ctx, g.ID, g, true, "test"); !errors.Is(err, ErrGigConflict) {
		t.Errorf("outdated gig: %v", err)
	}

	// From the gig to the setlist: technology does not concern it, date and people do.
	got.PA = "house"
	if got, err = s.SaveGig(ctx, g.ID, got, true, "test"); err != nil {
		t.Fatal(err)
	}
	if now, _ := s.Get(ctx, id); now.Version != sl.Version {
		t.Error("setlist touched without a reason")
	}
	got.Date = "2027-05-02"
	got.Fee = ""
	if got, err = s.SaveGig(ctx, g.ID, got, false, "test"); err != nil {
		t.Fatal(err)
	}
	if got.Fee != "secret" {
		t.Error("somebody who does not see the fee has deleted it")
	}
	if now, _ := s.Get(ctx, id); now.Version == sl.Version || now.Name != "27-05-02 - Street party Berlin" {
		t.Errorf("setlist after the gig has moved: %+v", now)
	}
	if _, err := s.Save(ctx, id, sl, "test"); !errors.Is(err, ErrConflict) {
		t.Errorf("outdated setlist: %v", err)
	}
	got.Date = ""
	if _, err := s.SaveGig(ctx, g.ID, got, true, "test"); err == nil {
		t.Error("gig with a setlist lost its date")
	}

	// Deleting: first the setlist, the gig stays.
	if err := s.DeleteGig(ctx, g.ID, "test"); err == nil {
		t.Error("gig deleted together with its setlist")
	}
	if err := s.Delete(ctx, id, "test"); err != nil {
		t.Fatal(err)
	}
	if now, err := s.Gig(ctx, g.ID); err != nil || now.SetlistID != 0 {
		t.Fatalf("gig without its setlist: %+v %v", now, err)
	}
	if err := s.DeleteGig(ctx, g.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Gig(ctx, g.ID); !errors.Is(err, ErrGigNotFound) {
		t.Errorf("deleted gig: %v", err)
	}
}

func TestGigsWithoutDateAndNewMembers(t *testing.T) {
	ctx := context.Background()
	s := openGigs(t)
	open, err := s.CreateGig(ctx, &GigDetail{Title: "Festival", State: "application"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	// A setlist without a gig creates one; whoever only plays is there.
	id, err := s.Create(ctx, &Setlist{Gig: Gig{Date: "2027-01-01"}, Present: []int64{1}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO person(id,name,is_member) VALUES (9,'Zoe',1)`); err != nil {
		t.Fatal(err)
	}
	gigs, err := s.Gigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gigs) != 2 || gigs[0].SetlistID != id || gigs[1].ID != open.ID {
		t.Fatalf("order: %+v", gigs)
	}
	if g := &gigs[0]; g.State != "confirmed" || state(g, 1) != "present" || state(g, 2) != "absent" || state(g, 8) != "present" || state(g, 9) != "open" {
		t.Errorf("line-up: %+v", g)
	}
	if _, err := s.Create(ctx, &Setlist{Gig: Gig{ID: open.ID}}, "test"); err == nil {
		t.Error("setlist for a gig without a date")
	}
	for name, bad := range map[string]GigDetail{
		"status": {State: "x"}, "date": {Date: "1.5."}, "time": {ArriveTime: "8"}, "audience": {Audience: "x"},
		"line-up": {Lineup: []Attendance{{1, "x"}}}, "person": {Lineup: []Attendance{{99, "present"}}},
		"role": {Substitutes: []Substitute{{PersonID: 5, Role: "x"}}},
	} {
		var ve ValidationError
		if _, err := s.CreateGig(ctx, &bad, "test"); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
