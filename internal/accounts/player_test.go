package accounts

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"testing"
)

func TestPlayerPassword(t *testing.T) {
	s := open(t)
	ensureAdmin(t, s, "ben", "kurz", true)
	u, _, err := s.Login(ctx, "ben", "kurz")
	if err != nil {
		t.Fatal(err)
	}
	token := func(password string) string {
		sum := md5.Sum([]byte(password + "salz"))
		return hex.EncodeToString(sum[:])
	}
	works := func(password string) bool {
		t.Helper()
		_, err1 := s.PlayerLogin(ctx, "Ben", password, "", "")
		_, err2 := s.PlayerLogin(ctx, "Ben", "", token(password), "salz")
		if (err1 == nil) != (err2 == nil) || err1 != nil && !errors.Is(err1, ErrLogin) {
			t.Fatalf("password: %v, token: %v", err1, err2)
		}
		return err1 == nil
	}
	if works("") || works("kurz") {
		t.Fatal("no access without a password for player apps")
	}
	first, err := s.PlayerPassword(ctx, u.ID)
	if err != nil || len(first) != 16 || !works(first) || works("kurz") || works("") {
		t.Fatalf("first password %q: %v", first, err)
	}
	if since, err := s.PlayerSince(ctx, u.ID); err != nil || since.IsZero() {
		t.Errorf("created: %v %v", since, err)
	}
	second, _ := s.PlayerPassword(ctx, u.ID)
	if works(first) || !works(second) {
		t.Error("a new password replaces the old one")
	}
	if err := s.ChangePassword(ctx, u.ID, "kurz", "lang genug!", ""); err != nil {
		t.Fatal(err)
	}
	if works(second) {
		t.Error("changing the password of the account removes the one for player apps")
	}
	if since, _ := s.PlayerSince(ctx, u.ID); !since.IsZero() {
		t.Errorf("created: %v", since)
	}

	// Blocked accounts are shut out.
	mia := User{Login: "mia", Bands: []string{"a"}, Active: true}
	if err := s.Create(ctx, &mia, "lang genug!"); err != nil {
		t.Fatal(err)
	}
	password, _ := s.PlayerPassword(ctx, mia.ID)
	mia.Active = false
	if err := s.Update(ctx, &mia, "", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlayerLogin(ctx, "mia", password, "", ""); !errors.Is(err, ErrLogin) {
		t.Errorf("blocked: %v", err)
	}
	if _, err := s.PlayerPassword(ctx, mia.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("password for a blocked account: %v", err)
	}
}
