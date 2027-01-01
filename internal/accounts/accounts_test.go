package accounts

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

var ctx = context.Background()

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "users.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func canLogin(t *testing.T, s *Store, login, password string) bool {
	t.Helper()
	_, _, err := s.Login(ctx, login, password)
	if err != nil && !errors.Is(err, ErrLogin) {
		t.Fatal(err)
	}
	return err == nil
}

func ensureAdmin(t *testing.T, s *Store, login, password string, want bool) {
	t.Helper()
	if changed, err := s.EnsureEnvUser(ctx, "admin", User{Login: login, Admin: true}, password); err != nil || changed != want {
		t.Fatalf("EnsureEnvUser(%s): changed=%v err=%v, want changed=%v", login, changed, err, want)
	}
}

func TestEnvAdmin(t *testing.T) {
	s := open(t)
	ensureAdmin(t, s, "Ben", "kurz", true) // existing passwords may be short
	u, token, err := s.Login(ctx, "ben", "kurz")
	if err != nil || !u.Admin {
		t.Fatalf("first login: %+v %v", u, err)
	}
	// A password changed in the app survives a restart …
	if err := s.ChangePassword(ctx, u.ID, "kurz", "in der App geändert", token); err != nil {
		t.Fatal(err)
	}
	ensureAdmin(t, s, "Ben", "kurz", false)
	if canLogin(t, s, "ben", "kurz") || !canLogin(t, s, "ben", "in der App geändert") {
		t.Fatal("restart must not reset the password")
	}
	// … and a new one in the .env resets it.
	ensureAdmin(t, s, "Ben", "vergessen", true)
	if !canLogin(t, s, "ben", "vergessen") {
		t.Fatal("reset by .env")
	}
	if _, _, ok, _ := s.Session(ctx, token); ok {
		t.Error("a reset signs out all devices")
	}
}

func TestEnvViewerKeepsRights(t *testing.T) {
	s := open(t)
	viewer := User{Login: "buehne", Bands: []string{"a"}}
	ensure := func(pw string, want bool) {
		if changed, err := s.EnsureEnvUser(ctx, "viewer", viewer, pw); err != nil || changed != want {
			t.Fatalf("%s: %v %v", pw, changed, err)
		}
	}
	ensureAdmin(t, s, "band", "pw", true)
	ensure("view", true)
	list, _ := s.List(ctx)
	u := list[1]
	u.EditSetlists = true
	if err := s.Update(ctx, &u, "", "", true); err != nil {
		t.Fatal(err)
	}
	ensure("neu", true)
	if list, _ := s.List(ctx); !list[1].EditSetlists {
		t.Error("rights set in the app must stay")
	}
	if err := s.Delete(ctx, u.ID, true); err != nil {
		t.Fatal(err)
	}
	ensure("neu", false) // deleted in the app stays deleted
}

func TestLastAdminStays(t *testing.T) {
	s := open(t)
	ensureAdmin(t, s, "a", "pw", true)
	list, _ := s.List(ctx)
	u := list[0]
	if err := s.Delete(ctx, u.ID, true); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete: %v", err)
	}
	u.Active = false
	if err := s.Update(ctx, &u, "", "", true); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("deactivate: %v", err)
	}
	if !canLogin(t, s, "a", "pw") {
		t.Fatal("rolled back")
	}
	// Even if the database has no admin any more, the next start restores the one from the .env.
	s.db.Exec(`UPDATE user SET is_active = 0`)
	ensureAdmin(t, s, "a", "pw", true)
	if !canLogin(t, s, "a", "pw") {
		t.Fatal("restored")
	}
}

func TestSessionExpiresAndRenews(t *testing.T) {
	s := open(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	ensureAdmin(t, s, "a", "pw", true)
	_, token, err := s.Login(ctx, "a", "pw")
	if err != nil {
		t.Fatal(err)
	}
	check := func(wantRenewed, wantOK bool) {
		t.Helper()
		if _, renewed, ok, err := s.Session(ctx, token); err != nil || renewed != wantRenewed || ok != wantOK {
			t.Fatalf("renewed=%v ok=%v err=%v", renewed, ok, err)
		}
	}
	check(false, true)
	now = now.Add(SessionLifetime - time.Hour)
	check(true, true)
	now = now.Add(SessionLifetime - time.Hour)
	check(true, true)
	now = now.Add(SessionLifetime + time.Hour)
	check(false, false)
}

func TestSubstituteAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.sqlite")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// A database from before substitutes could have an account and fees needed a right.
	if _, err := s.db.Exec(`ALTER TABLE user DROP COLUMN person_id; ALTER TABLE user DROP COLUMN see_terms`); err != nil {
		t.Fatal(err)
	}
	s.db.Exec(`INSERT INTO user(login, name, password_hash, created_at) VALUES ('old', 'Old', 'x', 0)`)
	s.Close()
	if s, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if list, err := s.List(ctx); err != nil || len(list) != 1 || list[0].PersonID != 0 || list[0].SeeTerms {
		t.Fatalf("after the update: %+v %v", list, err)
	}

	u := User{Login: "tim", Active: true, Bands: []string{"first-band"}, PersonID: 7, EditSetlists: true, EditRepertoire: true, SeeTerms: true}
	if err := s.Create(ctx, &u, "lang genug!"); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.Login(ctx, "tim", "lang genug!"); err != nil || got.PersonID != 7 || got.EditSetlists || got.EditRepertoire || got.SeeTerms {
		t.Fatalf("substitutes only view: %+v %v", got, err)
	}
	u.Admin = true
	if err := s.Update(ctx, &u, "", "", true); err != nil || u.PersonID != 0 {
		t.Fatalf("admins are no substitutes: %+v %v", u, err)
	}
}

func TestBandsOfFormerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.sqlite")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// Before users could have several bands, and admins had to be given theirs.
	if _, err := s.db.Exec(`DROP TABLE user_band; ALTER TABLE user ADD COLUMN band TEXT NOT NULL DEFAULT '';
		INSERT INTO user(login, name, password_hash, is_admin, band, created_at) VALUES ('ben', 'Ben', 'x', 1, '', 0), ('mia', 'Mia', 'x', 0, 'b', 0)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	check := func(ben, mia []string) {
		t.Helper()
		list, err := s.List(ctx)
		if err != nil || len(list) != 2 || !slices.Equal(list[0].Bands, ben) || !slices.Equal(list[1].Bands, mia) {
			t.Fatalf("%+v %v, want %v and %v", list, err, ben, mia)
		}
	}
	check(nil, []string{"b"})
	if changed, err := s.AssignAdminBands(ctx, []string{"a", "b"}); err != nil || !changed {
		t.Fatalf("admins get all bands: %v %v", changed, err)
	}
	check([]string{"a", "b"}, []string{"b"})

	// What is changed afterwards survives a restart.
	list, _ := s.List(ctx)
	list[0].Bands, list[1].Bands = nil, []string{"b", "a", "b"}
	for i := range list {
		if err := s.Update(ctx, &list[i], "", "", false); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.AssignAdminBands(ctx, []string{"a", "b", "c"}); err != nil || changed {
		t.Fatalf("only once: %v %v", changed, err)
	}
	check(nil, []string{"a", "b"})
}
