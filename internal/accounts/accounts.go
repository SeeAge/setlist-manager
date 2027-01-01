// Package accounts stores the users of the app, their rights and their sessions. They live in a
// database of their own (users.sqlite), because every band has a separate database and a user can have several bands.
package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

const (
	// SessionLifetime: a device stays signed in this long after its last contact with the server.
	SessionLifetime = 180 * 24 * time.Hour
	// renewAfter limits how often using a session writes to the database.
	renewAfter = 24 * time.Hour

	minPassword = 10
	maxPassword = 200
)

var (
	ErrNotFound  = msg.New("this user no longer exists")
	ErrLogin     = msg.New("wrong username or password")
	ErrLastAdmin = msg.New("this is the last active administrator – without them nobody could manage users any more")
)

// InputError is a problem with the entered data; the message is shown to the user.
type InputError struct{ *msg.Message }

func (e InputError) Unwrap() error { return e.Message }

func invalid(text string, params ...any) error { return InputError{msg.New(text, params...)} }

const schema = `
CREATE TABLE IF NOT EXISTS user (
    id              INTEGER PRIMARY KEY,
    login           TEXT    NOT NULL UNIQUE,            -- lower case
    name            TEXT    NOT NULL,
    password_hash   TEXT    NOT NULL,
    is_active       INTEGER NOT NULL DEFAULT 1,
    is_admin        INTEGER NOT NULL DEFAULT 0,         -- every right, and the administration of users and bands
    edit_setlists   INTEGER NOT NULL DEFAULT 0,
    edit_repertoire INTEGER NOT NULL DEFAULT 0,
    see_terms       INTEGER NOT NULL DEFAULT 0,         -- fee and admission of the gigs
    person_id       INTEGER NOT NULL DEFAULT 0,         -- substitute: person.id in the database of their only band, 0 = none
    created_at      INTEGER NOT NULL,
    last_login_at   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS session (
    token_hash      TEXT    PRIMARY KEY,                -- SHA-256, so a copy of the database opens no session
    user_id         INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
    last_seen_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_session_user ON session(user_id);
-- Passwords for player apps, see player.go.
CREATE TABLE IF NOT EXISTS player_access (
    user_id         INTEGER PRIMARY KEY REFERENCES user(id) ON DELETE CASCADE,
    password        TEXT    NOT NULL,                   -- readable, the protocol of the apps needs it
    created_at      INTEGER NOT NULL
);
-- Audio files of a single user, see exercises.go. The files are in data/exercises/<id><ext>.
CREATE TABLE IF NOT EXISTS exercise (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,  -- never used again: devices keep files by ID
    user_id         INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
    title           TEXT    NOT NULL,
    ext             TEXT    NOT NULL,
    size            INTEGER NOT NULL,
    position        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_exercise_user ON exercise(user_id);
CREATE TABLE IF NOT EXISTS exercise_list (
    user_id         INTEGER PRIMARY KEY REFERENCES user(id) ON DELETE CASCADE,
    name            TEXT    NOT NULL
);
-- Where a user lives, for the mileage log, see home.go.
CREATE TABLE IF NOT EXISTS home (
    user_id         INTEGER PRIMARY KEY REFERENCES user(id) ON DELETE CASCADE,
    address         TEXT    NOT NULL
);
-- Credentials from the environment that were already taken over (hash), see EnsureEnvUser.
CREATE TABLE IF NOT EXISTS env_user (key TEXT PRIMARY KEY, hash TEXT NOT NULL);
-- What concerns all bands: first_band (ID), admin_bands (see AssignAdminBands).
CREATE TABLE IF NOT EXISTS setting (key TEXT PRIMARY KEY, value TEXT NOT NULL);
`

// bandSchema: the bands a user may open, admins included. band is the ID; it stays when the band is deleted, for restoring it.
const bandSchema = `CREATE TABLE user_band (
    user_id         INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
    band            TEXT    NOT NULL,
    PRIMARY KEY (user_id, band)
) WITHOUT ROWID`

// User is an account. Everybody may view the data of their bands; the Edit flags allow changes, in all of them.
// The account of a substitute (PersonID) only sees the setlists that person is entered in, and all recordings.
type User struct {
	ID             int64    `json:"id"`
	Login          string   `json:"login"`
	Name           string   `json:"name"`
	Active         bool     `json:"active"`
	Admin          bool     `json:"admin"`
	Bands          []string `json:"bands"` // IDs; only admins may have none
	EditSetlists   bool     `json:"editSetlists"`
	EditRepertoire bool     `json:"editRepertoire"`
	SeeTerms       bool     `json:"seeTerms"`  // fee and admission of the gigs; whoever edits gigs may change them too
	PersonID       int64    `json:"personId"`  // substitute in the database of their only band, 0 = none
	LastLogin      int64    `json:"lastLogin"` // Unix seconds, 0 = never
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens or creates the user database at path.
func Open(ctx context.Context, path string) (*Store, error) {
	d, err := db.Connect(path)
	if err != nil {
		return nil, err
	}
	if _, err := d.ExecContext(ctx, schema); err != nil {
		d.Close()
		return nil, fmt.Errorf("Benutzerdatenbank %s: %w", path, err)
	}
	// Databases from before substitutes could have an account, and from before the right to see fees.
	for _, column := range []string{"person_id", "see_terms"} {
		if err := addColumn(ctx, d, column); err != nil {
			d.Close()
			return nil, fmt.Errorf("Benutzerdatenbank %s: %w", path, err)
		}
	}
	s := &Store{db: d, now: time.Now}
	if err := s.addUserBands(ctx); err != nil {
		d.Close()
		return nil, fmt.Errorf("Benutzerdatenbank %s: %w", path, err)
	}
	return s, nil
}

// addUserBands creates the table user_band. In an older database every user except the admins had exactly one
// band, in user.band. That column stays there unused, so the former version of the app can still open the database.
func (s *Store) addUserBands(ctx context.Context) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'user_band'`).Scan(&n); err != nil || n > 0 {
			return err
		}
		if _, err := tx.ExecContext(ctx, bandSchema); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('user') WHERE name = 'band'`).Scan(&n); err != nil || n == 0 {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO user_band(user_id, band) SELECT id, band FROM user WHERE band <> ''`)
		return err
	})
}

// AssignAdminBands gives every admin all bands, once per database: admins used to see all bands without having
// them assigned, and an update should not take any away. changed is false if that was already done.
func (s *Store) AssignAdminBands(ctx context.Context, bands []string) (changed bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO setting (key, value) VALUES ('admin_bands', 'assigned')`)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		for _, band := range bands {
			res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_band(user_id, band) SELECT id, ? FROM user WHERE is_admin = 1`, band)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				changed = true
			}
		}
		return nil
	})
	return changed && err == nil, err
}

// AssignBand lets a user open one more band.
func (s *Store) AssignBand(ctx context.Context, id int64, band string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO user_band(user_id, band) VALUES (?, ?)`, id, band)
	return err
}

func setBands(ctx context.Context, tx *sql.Tx, id int64, bands []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_band WHERE user_id = ?`, id); err != nil {
		return err
	}
	for _, band := range bands {
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_band(user_id, band) VALUES (?, ?)`, id, band); err != nil {
			return err
		}
	}
	return nil
}

// addColumn adds a column to the users of an older database, with 0 for everybody.
func addColumn(ctx context.Context, d *sql.DB, column string) error {
	has, err := db.HasColumn(ctx, d, "user", column)
	if err != nil || has {
		return err
	}
	_, err = d.ExecContext(ctx, `ALTER TABLE user ADD COLUMN `+column+` INTEGER NOT NULL DEFAULT 0`)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// FirstBand is the ID of the first band, "" if not set yet.
func (s *Store) FirstBand(ctx context.Context) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM setting WHERE key = 'first_band'`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SetFirstBand remembers which band is the first one.
func (s *Store) SetFirstBand(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO setting (key, value) VALUES ('first_band', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, id)
	return err
}

const userColumns = `u.id, u.login, u.name, u.is_active, u.is_admin, (SELECT group_concat(b.band, ' ') FROM user_band b WHERE b.user_id = u.id),
	u.edit_setlists, u.edit_repertoire, u.see_terms, u.person_id, u.last_login_at`

func scanUser(row interface{ Scan(...any) error }, more ...any) (User, error) {
	var u User
	var bands sql.NullString
	err := row.Scan(append([]any{&u.ID, &u.Login, &u.Name, &u.Active, &u.Admin, &bands, &u.EditSetlists, &u.EditRepertoire, &u.SeeTerms, &u.PersonID, &u.LastLogin}, more...)...)
	u.Bands = cleanBands(strings.Fields(bands.String)) // IDs have no spaces
	return u, err
}

// List returns all users by name.
func (s *Store) List(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM user u ORDER BY u.name COLLATE NOCASE, u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

// cleanBands sorts the IDs and drops empty and double ones; never nil, for the JSON.
func cleanBands(bands []string) []string {
	out := []string{}
	for _, b := range bands {
		if b != "" {
			out = append(out, b)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func normalizeLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

func clean(u *User) error {
	u.Name = strings.TrimSpace(u.Name)
	if u.Name == "" {
		u.Name = strings.TrimSpace(u.Login) // as typed, with capitals
	}
	u.Login = normalizeLogin(u.Login)
	u.Bands = cleanBands(u.Bands)
	switch {
	case u.Login == "":
		return invalid("please enter a username")
	case strings.ContainsFunc(u.Login, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return invalid("the username must not contain spaces")
	case utf8.RuneCountInString(u.Login) > 60 || utf8.RuneCountInString(u.Name) > 60:
		return invalid("name and username may have at most 60 characters")
	case !u.Admin && len(u.Bands) == 0:
		return invalid("please choose a band")
	case !u.Admin && u.PersonID != 0 && len(u.Bands) > 1:
		return invalid("the account of a substitute belongs to exactly one band")
	}
	if u.Admin { // admins may do everything in their bands; stale restrictions would only confuse
		u.EditSetlists, u.EditRepertoire, u.SeeTerms, u.PersonID = false, false, false, 0
	}
	if u.PersonID != 0 { // substitutes only view
		u.EditSetlists, u.EditRepertoire, u.SeeTerms = false, false, false
	}
	return nil
}

func checkNewPassword(password string) error {
	if utf8.RuneCountInString(password) < minPassword {
		return invalid("the password needs at least {min} characters", "min", minPassword)
	}
	if len(password) > maxPassword {
		return invalid("the password is too long")
	}
	return nil
}

func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func checkLoginFree(ctx context.Context, tx *sql.Tx, login string, id int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM user WHERE login = ? AND id <> ?`, login, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return invalid("the username “{login}” already exists", "login", login)
	}
	return nil
}

func hasAdmin(ctx context.Context, tx *sql.Tx) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM user WHERE is_admin = 1 AND is_active = 1`).Scan(&n)
	return n > 0, err
}

func requireAdminLeft(ctx context.Context, tx *sql.Tx) error {
	if ok, err := hasAdmin(ctx, tx); err != nil || ok {
		return err
	}
	return ErrLastAdmin
}

func (s *Store) insert(ctx context.Context, tx *sql.Tx, u *User, hash string) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO user(login, name, password_hash, is_active, is_admin, edit_setlists, edit_repertoire, see_terms, person_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Login, u.Name, hash, u.Active, u.Admin, u.EditSetlists, u.EditRepertoire, u.SeeTerms, u.PersonID, s.now().Unix())
	if err != nil {
		return err
	}
	if u.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	return setBands(ctx, tx, u.ID, u.Bands)
}

// Create adds a user and sets u.ID.
func (s *Store) Create(ctx context.Context, u *User, password string) error {
	if err := clean(u); err != nil {
		return err
	}
	if err := checkNewPassword(password); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkLoginFree(ctx, tx, u.Login, 0); err != nil {
			return err
		}
		return s.insert(ctx, tx, u, hash)
	})
}

// Update saves u; an empty password keeps the current one. A new password or deactivating the
// account signs the user out on all devices, except for the session keepToken ("" = none).
// needAdmin: refuse with ErrLastAdmin if no active admin would be left.
func (s *Store) Update(ctx context.Context, u *User, password, keepToken string, needAdmin bool) error {
	if err := clean(u); err != nil {
		return err
	}
	hash := ""
	if password != "" {
		if err := checkNewPassword(password); err != nil {
			return err
		}
		var err error
		if hash, err = hashPassword(password); err != nil {
			return err
		}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkLoginFree(ctx, tx, u.Login, u.ID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE user SET login = ?, name = ?, is_active = ?, is_admin = ?, edit_setlists = ?, edit_repertoire = ?, see_terms = ?, person_id = ?,
			password_hash = CASE WHEN ? = '' THEN password_hash ELSE ? END WHERE id = ?`,
			u.Login, u.Name, u.Active, u.Admin, u.EditSetlists, u.EditRepertoire, u.SeeTerms, u.PersonID, hash, hash, u.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if err := setBands(ctx, tx, u.ID, u.Bands); err != nil {
			return err
		}
		if hash != "" || !u.Active {
			if err := dropSessions(ctx, tx, u.ID, keepToken); err != nil {
				return err
			}
		}
		if !needAdmin {
			return nil
		}
		return requireAdminLeft(ctx, tx)
	})
}

// LockSubstitute deactivates the accounts of a substitute who was deleted from the band and signs them out.
func (s *Store) LockSubstitute(ctx context.Context, band string, person int64) error {
	const linked = `person_id = ? AND id IN (SELECT user_id FROM user_band WHERE band = ?)`
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{"session", "player_access"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id IN (SELECT id FROM user WHERE `+linked+`)`, person, band); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE user SET is_active = 0 WHERE `+linked, person, band)
		return err
	})
}

// Delete removes a user and signs them out everywhere. needAdmin as in Update.
func (s *Store) Delete(ctx context.Context, id int64, needAdmin bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM user WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if !needAdmin {
			return nil
		}
		return requireAdminLeft(ctx, tx)
	})
}

// ChangePassword sets a user's own password after checking the current one (ErrLogin if wrong).
// The session token stays signed in, all other devices have to sign in again.
func (s *Store) ChangePassword(ctx context.Context, id int64, current, password, token string) error {
	var old string
	if err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM user WHERE id = ?`, id).Scan(&old); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if !checkPassword(old, current) {
		return ErrLogin
	}
	if err := checkNewPassword(password); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE user SET password_hash = ? WHERE id = ?`, hash, id); err != nil {
			return err
		}
		return dropSessions(ctx, tx, id, token)
	})
}

// ---------------------------------------------------------------- sessions

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// dropSessions signs a user out everywhere except for the session keepToken, player apps included.
func dropSessions(ctx context.Context, tx *sql.Tx, userID int64, keepToken string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM player_access WHERE user_id = ?`, userID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM session WHERE user_id = ? AND token_hash <> ?`, userID, tokenHash(keepToken))
	return err
}

// Login checks the password and starts a session. ErrLogin says neither whether the user exists
// nor whether the account is deactivated.
func (s *Store) Login(ctx context.Context, login, password string) (User, string, error) {
	var hash string
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+`, u.password_hash FROM user u WHERE u.login = ?`, normalizeLogin(login)), &hash)
	if errors.Is(err, sql.ErrNoRows) {
		checkPassword(dummyHash, password)
		return User{}, "", ErrLogin
	}
	if err != nil {
		return User{}, "", err
	}
	if !checkPassword(hash, password) || !u.Active {
		return User{}, "", ErrLogin
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM session WHERE last_seen_at < ?`, now.Add(-SessionLifetime).Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user SET last_login_at = ? WHERE id = ?`, now.Unix(), u.ID); err != nil {
			return err
		}
		// Only if the password is still the checked one: it may have been changed meanwhile.
		res, err := tx.ExecContext(ctx, `INSERT INTO session(token_hash, user_id, last_seen_at)
			SELECT ?, id, ? FROM user WHERE id = ? AND is_active = 1 AND password_hash = ?`, tokenHash(token), now.Unix(), u.ID, hash)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrLogin
		}
		return nil
	})
	if err != nil {
		return User{}, "", err
	}
	u.LastLogin = now.Unix()
	return u, token, nil
}

// Session returns the user of a session with their current rights; ok is false if the session is
// unknown or expired. renewed: the session was extended, so the cookie should be as well.
func (s *Store) Session(ctx context.Context, token string) (u User, renewed, ok bool, err error) {
	if token == "" {
		return User{}, false, false, nil
	}
	now := s.now()
	var seen int64
	u, err = scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+`, s.last_seen_at FROM session s JOIN user u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.last_seen_at >= ? AND u.is_active = 1`, tokenHash(token), now.Add(-SessionLifetime).Unix()), &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, false, nil
	}
	if err != nil {
		return User{}, false, false, err
	}
	if now.Sub(time.Unix(seen, 0)) > renewAfter {
		if _, err := s.db.ExecContext(ctx, `UPDATE session SET last_seen_at = ? WHERE token_hash = ?`, now.Unix(), tokenHash(token)); err != nil {
			return User{}, false, false, err
		}
		renewed = true
	}
	return u, renewed, true, nil
}

// Logout ends a session.
func (s *Store) Logout(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM session WHERE token_hash = ?`, tokenHash(token))
	return err
}

// ---------------------------------------------------------------- accounts from the environment

// EnsureEnvUser takes over an account from the environment (.env): on the first start, and again
// whenever its login or password there has changed. So an existing installation keeps its access, and a
// forgotten admin password can be reset in the .env, while passwords changed in the app survive a restart.
// An admin is also restored if no active admin is left. An account that exists keeps its bands. key names the setting, u the account if it is new.
func (s *Store) EnsureEnvUser(ctx context.Context, key string, u User, password string) (changed bool, err error) {
	if err := clean(&u); err != nil {
		return false, err
	}
	credentials := u.Login + "\n" + password
	var known string
	if err := s.db.QueryRowContext(ctx, `SELECT hash FROM env_user WHERE key = ?`, key).Scan(&known); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	taken := known != "" && checkPassword(known, credentials)
	if taken && !u.Admin {
		return false, nil
	}
	hash, err := hashPassword(password)
	if err != nil {
		return false, err
	}
	if known, err = hashPassword(credentials); err != nil {
		return false, err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if taken {
			if ok, err := hasAdmin(ctx, tx); err != nil || ok {
				return err
			}
		}
		changed = true
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM user WHERE login = ?`, u.Login).Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			u.Active = true
			err = s.insert(ctx, tx, &u, hash)
		case err != nil:
		case u.Admin:
			if _, err = tx.ExecContext(ctx, `UPDATE user SET password_hash = ?, is_active = 1, is_admin = 1, edit_setlists = 0, edit_repertoire = 0, see_terms = 0, person_id = 0 WHERE id = ?`, hash, id); err == nil {
				err = dropSessions(ctx, tx, id, "")
			}
		default: // rights set in the app stay
			if _, err = tx.ExecContext(ctx, `UPDATE user SET password_hash = ? WHERE id = ?`, hash, id); err == nil {
				err = dropSessions(ctx, tx, id, "")
			}
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO env_user(key, hash) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET hash = excluded.hash`, key, known)
		return err
	})
	return changed && err == nil, err
}
