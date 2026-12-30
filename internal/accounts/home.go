package accounts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

const maxAddress = 300

// Home returns where the user lives, for the mileage log; "" = not entered. It is nobody else's business: only the
// user gets it, administrators do not.
func (s *Store) Home(ctx context.Context, user int64) (string, error) {
	var address string
	err := s.db.QueryRowContext(ctx, `SELECT address FROM home WHERE user_id = ?`, user).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return address, err
}

// SetHome stores where the user lives; "" removes it.
func (s *Store) SetHome(ctx context.Context, user int64, address string) error {
	address = strings.Join(strings.Fields(address), " ")
	if utf8.RuneCountInString(address) > maxAddress {
		return invalid("a text is too long (max. {max} characters)", "max", maxAddress)
	}
	if address == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM home WHERE user_id = ?`, user)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO home(user_id, address) VALUES (?, ?) ON CONFLICT(user_id) DO UPDATE SET address = excluded.address`, user, address)
	return err
}

// DB is the database of the users, for what is kept next to them.
func (s *Store) DB() *sql.DB { return s.db }
