package accounts

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// Player apps (Subsonic API) do not send the password but md5(password + salt), so the server has to know the
// password itself. That rules out the password of the account, of which only a hash is stored. Instead every
// user can have a second, random one that only opens the recordings.

// 16 characters out of 32 are 80 bits, which nobody guesses; without 0, 1, l and o, because it is typed on a phone.
const (
	playerAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	playerLength   = 16
)

// PlayerPassword creates the password for player apps of a user. An earlier one stops working.
func (s *Store) PlayerPassword(ctx context.Context, id int64) (string, error) {
	raw := make([]byte, playerLength)
	rand.Read(raw)
	for i, b := range raw {
		raw[i] = playerAlphabet[int(b)%len(playerAlphabet)]
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO player_access(user_id, password, created_at)
		SELECT id, ?, ? FROM user WHERE id = ? AND is_active = 1
		ON CONFLICT(user_id) DO UPDATE SET password = excluded.password, created_at = excluded.created_at`, string(raw), s.now().Unix(), id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return string(raw), nil
}

// PlayerSince tells when the password for player apps was created, the zero time if there is none.
func (s *Store) PlayerSince(ctx context.Context, id int64) (time.Time, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT created_at FROM player_access WHERE user_id = ?`, id).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return time.Unix(at, 0), err
}

// RemovePlayer signs the player apps of a user out.
func (s *Store) RemovePlayer(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM player_access WHERE user_id = ?`, id)
	return err
}

// PlayerLogin checks what a player app sends: the password, or token = md5(password + salt) in hex.
func (s *Store) PlayerLogin(ctx context.Context, login, password, token, salt string) (User, error) {
	var want string
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+`, p.password FROM user u JOIN player_access p ON p.user_id = u.id
		WHERE u.login = ? AND u.is_active = 1`, normalizeLogin(login)), &want)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrLogin
	}
	if err != nil {
		return User{}, err
	}
	got := password
	if token != "" {
		sum := md5.Sum([]byte(want + salt))
		want, got = hex.EncodeToString(sum[:]), token
	}
	if subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		return User{}, ErrLogin
	}
	return u, nil
}
