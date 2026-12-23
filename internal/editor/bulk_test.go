package editor

import (
	"context"
	"errors"
	"testing"
)

func TestBulkUpdate(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	no, yes, rock := false, true, "Rock"
	// 1 Angels, 2 Angels (L), 3 Black Velvet. Paula (5) can sing them, Emma (6) entry removed.
	if _, err := s.BulkUpdate(ctx, []int64{1, 2, 3}, BulkChange{Readiness: map[string]string{"5": "yes", "6": "prep"}}, "t"); err != nil {
		t.Fatal(err)
	}
	n, err := s.BulkUpdate(ctx, []int64{1, 3}, BulkChange{Active: &no, AcousticOK: &yes, Genre: &rock, Readiness: map[string]string{"6": ""}}, "t")
	if err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	a1, _ := s.GetSong(ctx, 1)
	a2, _ := s.GetSong(ctx, 2)
	a3, _ := s.GetSong(ctx, 3)
	if a1.Readiness["5"] != "yes" || a1.Readiness["6"] != "" || a1.Active || !a1.AcousticOK || a1.Genre != "Rock" {
		t.Fatalf("a1 %+v", a1)
	}
	// Angels (L) was not selected: keeps active, its readiness for Emma, but shares the work's genre.
	if !a2.Active || a2.Readiness["6"] != "prep" || a2.Genre != "Rock" {
		t.Fatalf("a2 %+v", a2)
	}
	if a3.Readiness["5"] != "yes" || a3.Active {
		t.Fatalf("a3 %+v", a3)
	}
	var ve ValidationError
	if _, err := s.BulkUpdate(ctx, []int64{1}, BulkChange{}, "t"); !errors.As(err, &ve) {
		t.Fatalf("empty change: %v", err)
	}
	if _, err := s.BulkUpdate(ctx, []int64{1, 9999}, BulkChange{Active: &yes}, "t"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
	if a, _ := s.GetSong(ctx, 1); a.Active {
		t.Fatal("failed bulk update was not rolled back")
	}
}

func TestBulkDelete(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openDemo(t))
	sl := &Setlist{Gig: Gig{Date: "2026-12-24"}, Sections: []Section{{Kind: "set", Name: "Set 1", Entries: []Entry{{ArrangementID: 3}}}}}
	if _, err := s.Create(ctx, sl, "t"); err != nil {
		t.Fatal(err)
	}
	res, err := s.BulkDelete(ctx, []int64{2, 3, 4}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 2 || len(res.Skipped) != 1 || res.Skipped[0].ID != 3 || res.Skipped[0].UsedIn != 1 {
		t.Fatalf("%+v", res)
	}
	if _, err := s.GetSong(ctx, 2); !errors.Is(err, ErrNotFound) {
		t.Fatal("2 still there")
	}
	if _, err := s.GetSong(ctx, 1); err != nil {
		t.Fatal("Angels must stay")
	}
}
