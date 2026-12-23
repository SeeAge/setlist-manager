package lyrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/richtext"
)

// Color conventions of the band. A text uses one of two modes:
//
//   - voices: who sings what (Hauptstimme, Zweitstimme, Duett, Alle, Publikum, Anweisungen)
//   - persons: for songs everyone sings, one color per singer (person.color) plus Mehrstimmig
//
// The voice keys are fixed (richtext.Voices); labels, colors and which ones get a button in the
// editor are stored in app_setting 'lyrics.voices'.

// Modes of a text.
const (
	ModeVoices  = "voices"
	ModePersons = "persons"
)

// Voice is one voice of the conventions.
type Voice struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Color  string `json:"color"`
	Mode   string `json:"mode"`   // voices or persons: in which editor mode it is offered
	Button bool   `json:"button"` // offered as a button in the editor
}

// PersonColor is a singer in the persons mode. Persons without a color get no button.
type PersonColor struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	// PrintColor is the color on white paper (print versions); "" = as Color.
	PrintColor string `json:"printColor"`
	Active     bool   `json:"active"`
}

// Colors are all configurable lyrics colors.
type Colors struct {
	Voices  []Voice       `json:"voices"`
	Persons []PersonColor `json:"persons"`
	// PrintMulti is the print color of titles sung by several singers (Duett, Alle).
	PrintMulti string `json:"printMulti"`
}

// DefaultPrintMulti is the orange of duets and "Alle" in the print sheets.
const DefaultPrintMulti = "#ff9900"

// DefaultVoices are the color conventions. "Blau" is the cyan of the
// stage view, "Pink" needs no button.
func DefaultVoices() []Voice {
	return []Voice{
		{"1", "Hauptstimme", "#ffffff", ModeVoices, true},
		{"2", "Zweitstimme", "#00ffff", ModeVoices, true},
		{"duet", "Duett", "#00ff00", ModeVoices, true},
		{"all", "Alle", "#ff66ff", ModeVoices, false},
		{"audience", "Publikum", "#ff9900", ModeVoices, true},
		{"cue", "Anweisungen", "#ffff00", ModeVoices, true},
		{"multi", "Mehrstimmig", "#ffffff", ModePersons, true},
	}
}

// ErrColor is returned for invalid color settings.
var ErrColor = msg.New("invalid color setting")

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

const (
	voicesKey     = "lyrics.voices"
	printMultiKey = "print.multi"
)

// Colors loads the voices (defaults merged with the stored changes) and the persons.
func (s *Store) Colors(ctx context.Context) (Colors, error) {
	c := Colors{Voices: DefaultVoices(), Persons: []PersonColor{}, PrintMulti: DefaultPrintMulti}
	var multi string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, printMultiKey).Scan(&multi); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	if hexColor.MatchString(multi) {
		c.PrintMulti = multi
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, voicesKey).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	if raw != "" {
		var stored []Voice
		if err := json.Unmarshal([]byte(raw), &stored); err == nil {
			for i, v := range c.Voices {
				for _, st := range stored {
					if st.Key == v.Key {
						if strings.TrimSpace(st.Label) != "" {
							c.Voices[i].Label = st.Label
						}
						if hexColor.MatchString(st.Color) {
							c.Voices[i].Color = strings.ToLower(st.Color)
						}
						c.Voices[i].Button = st.Button
					}
				}
			}
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, COALESCE(color, ''), COALESCE(print_color, ''), is_active FROM person
		ORDER BY is_active DESC, is_member DESC, name COLLATE NOCASE`)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var p PersonColor
		if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.PrintColor, &p.Active); err != nil {
			return c, err
		}
		c.Persons = append(c.Persons, p)
	}
	return c, rows.Err()
}

// SaveColors stores voice labels/colors/buttons and the print color of duets. Unknown voice keys are
// rejected. The colors of the persons are saved with the person (editor.SavePerson, page "Personen").
func (s *Store) SaveColors(ctx context.Context, c Colors) (Colors, error) {
	known := map[string]bool{}
	for _, v := range DefaultVoices() {
		known[v.Key] = true
	}
	stored := []Voice{}
	for _, v := range c.Voices {
		v.Label = strings.TrimSpace(v.Label)
		if !known[v.Key] || !hexColor.MatchString(v.Color) || v.Label == "" || len(v.Label) > 40 {
			return Colors{}, msg.New("invalid color setting: voice “{voice}”", "voice", v.Key).Of(ErrColor)
		}
		stored = append(stored, Voice{Key: v.Key, Label: v.Label, Color: strings.ToLower(v.Color), Button: v.Button})
	}
	if len(c.Persons) > 0 { // sent by an app from before the page "Personen" had the colors
		return Colors{}, msg.New("the colors of the singers are now under “People”, please reload the app").Of(ErrColor)
	}
	if c.PrintMulti != "" && !hexColor.MatchString(c.PrintMulti) {
		return Colors{}, msg.New("invalid print color “{color}”", "color", c.PrintMulti).Of(ErrColor)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Colors{}, err
	}
	defer tx.Rollback()
	if len(stored) > 0 {
		raw, _ := json.Marshal(stored)
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, voicesKey, string(raw), now()); err != nil {
			return Colors{}, err
		}
	}
	if c.PrintMulti != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, printMultiKey, strings.ToLower(c.PrintMulti), now()); err != nil {
			return Colors{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Colors{}, err
	}
	return s.Colors(ctx)
}

func validMode(m string) bool { return m == ModeVoices || m == ModePersons }

// MapImportedColors converts, once per database, the colors of texts imported before the
// conventions existed (e.g. green as data-color) into voices, so the editor shows them as
// Duett, Publikum, … The revision stays: the text looks the same. It returns the number of
// changed texts.
func (s *Store) MapImportedColors(ctx context.Context) (int, error) {
	const flag = "seed.lyrics_voices"
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM app_setting WHERE key = ?`, flag).Scan(&n); err != nil || n > 0 {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, content_html FROM lyrics WHERE content_html LIKE '%data-color%'`)
	if err != nil {
		return 0, err
	}
	type text struct {
		id   int64
		html string
	}
	var texts []text
	for rows.Next() {
		var t text
		if err := rows.Scan(&t.id, &t.html); err != nil {
			rows.Close()
			return 0, err
		}
		texts = append(texts, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	changed := 0
	for _, t := range texts {
		paras, err := richtext.Parse(t.html)
		if err != nil || !richtext.MapColors(paras) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE lyrics SET content_html = ? WHERE id = ?`, richtext.Render(paras), t.id); err != nil {
			return 0, err
		}
		changed++
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_setting (key, value) VALUES (?, 'true')`, flag); err != nil {
		return 0, err
	}
	return changed, tx.Commit()
}
