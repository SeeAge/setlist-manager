package editor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
)

// paddingKey is the app_setting with the default padding for new setlists, in percent.
const paddingKey = "setlist.padding_pct"

// DefaultPaddingPct applies while nothing is configured (7 %).
const DefaultPaddingPct = 7.0

// DefaultPadding returns the padding that new setlists get.
func (s *Store) DefaultPadding(ctx context.Context) (float64, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, paddingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultPaddingPct, nil
	}
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 || v > 100 {
		return DefaultPaddingPct, nil
	}
	return v, nil
}

// SetDefaultPadding stores the padding for new setlists.
func (s *Store) SetDefaultPadding(ctx context.Context, pct float64) error {
	if pct < 0 || pct > 100 {
		return invalid("the padding must be between 0 and 100%")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		paddingKey, strconv.FormatFloat(pct, 'f', -1, 64), now())
	return err
}

const printSizesKey = "print.sizes"

// PrintSizes returns the font size of each print version in percent of its standard size
// (key = profile such as "stage"); versions without an entry print at 100 %.
func (s *Store) PrintSizes(ctx context.Context) (map[string]int, error) {
	sizes := map[string]int{}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, printSizesKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return sizes, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &sizes); err != nil {
		return map[string]int{}, nil
	}
	useCurrentNames(sizes, printNames)
	return sizes, nil
}

// SetPrintSize stores the font size of one print version (50–300 %).
func (s *Store) SetPrintSize(ctx context.Context, profile string, pct int) (map[string]int, error) {
	if !printProfile.MatchString(profile) {
		return nil, invalid("unknown print version")
	}
	profile = currentName(profile, printNames)
	if pct < 50 || pct > 300 {
		return nil, invalid("the text size must be between 50 and 300%")
	}
	sizes, err := s.PrintSizes(ctx)
	if err != nil {
		return nil, err
	}
	sizes[profile] = pct
	raw, _ := json.Marshal(sizes)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		printSizesKey, string(raw), now()); err != nil {
		return nil, err
	}
	return sizes, nil
}

const (
	printColumnsKey = "print.columns"
	stageColumnsKey = "stage.columns"
)

// Former names of the live views and print versions. Databases have settings under them, and a device
// that has not loaded the new version of the app yet still sends them.
var (
	viewNames  = map[string]string{"buehne": "vocals", "metronom": "metronome"}
	printNames = map[string]string{"mischer": "mixer", "licht": "lights", "gross": "large"}
)

func currentName(name string, names map[string]string) string {
	if current, ok := names[name]; ok {
		return current
	}
	return name
}

// useCurrentNames moves the values under former names to the current ones; a value already there wins.
func useCurrentNames[V any](values map[string]V, names map[string]string) {
	for former, current := range names {
		v, ok := values[former]
		if !ok {
			continue
		}
		if _, taken := values[current]; !taken {
			values[current] = v
		}
		delete(values, former)
	}
}

// PrintColumns returns the chosen columns of each print version (key = profile such as "mixer") in
// print order; versions without an entry print their standard columns. The app knows the columns.
func (s *Store) PrintColumns(ctx context.Context) (map[string][]string, error) {
	return s.columns(ctx, printColumnsKey)
}

// SetPrintColumns stores the columns of one print version; none = back to the standard.
// The title is always printed, and the GEMA list has fixed columns.
func (s *Store) SetPrintColumns(ctx context.Context, profile string, keys []string) (map[string][]string, error) {
	if !printProfile.MatchString(profile) || profile == "gema" {
		return nil, invalid("the columns of this print version cannot be changed")
	}
	return s.setColumns(ctx, printColumnsKey, currentName(profile, printNames), keys)
}

// StageColumns returns the chosen columns of the setlist in each live view and of the tables of the
// repertoire and the gigs (key = view, see SetStageColumns); views without an entry show their standard columns.
func (s *Store) StageColumns(ctx context.Context) (map[string][]string, error) {
	return s.columns(ctx, stageColumnsKey)
}

// SetStageColumns stores the columns of one live view or table for the whole band; none = back to the standard.
func (s *Store) SetStageColumns(ctx context.Context, view string, keys []string) (map[string][]string, error) {
	switch view = currentName(view, viewNames); view {
	case "vocals", "metronome", "keyboard", "repertoire", "gigs":
		return s.setColumns(ctx, stageColumnsKey, view, keys)
	}
	return nil, invalid("unknown view")
}

func (s *Store) columns(ctx context.Context, setting string) (map[string][]string, error) {
	columns := map[string][]string{}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, setting).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return columns, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &columns); err != nil || columns == nil {
		return map[string][]string{}, nil
	}
	if setting == stageColumnsKey {
		useCurrentNames(columns, viewNames)
	} else {
		useCurrentNames(columns, printNames)
	}
	return columns, nil
}

// setColumns stores the columns of one version in a setting; the title has to stay visible.
func (s *Store) setColumns(ctx context.Context, setting, version string, keys []string) (map[string][]string, error) {
	if len(keys) > 40 {
		return nil, invalid("too many columns")
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if !columnKey.MatchString(k) || seen[k] {
			return nil, invalid("invalid column “{column}”", "column", k)
		}
		seen[k] = true
	}
	if len(keys) > 0 && !seen["title"] {
		return nil, invalid("the column Title must stay visible")
	}
	columns, err := s.columns(ctx, setting)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		delete(columns, version)
	} else {
		columns[version] = keys
	}
	raw, _ := json.Marshal(columns)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		setting, string(raw), now()); err != nil {
		return nil, err
	}
	return columns, nil
}

const printWidthsKey = "print.widths"

// PrintWidths returns the column widths of each print version (key = profile such as "mixer") in percent of
// the table; columns without an entry share the rest.
func (s *Store) PrintWidths(ctx context.Context) (map[string]map[string]float64, error) {
	widths := map[string]map[string]float64{}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, printWidthsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return widths, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &widths); err != nil || widths == nil {
		return map[string]map[string]float64{}, nil
	}
	return widths, nil
}

// SetPrintWidths stores the column widths of one print version; none = automatic widths.
func (s *Store) SetPrintWidths(ctx context.Context, profile string, columns map[string]float64) (map[string]map[string]float64, error) {
	if !printProfile.MatchString(profile) {
		return nil, invalid("unknown print version")
	}
	if len(columns) > 40 {
		return nil, invalid("too many columns")
	}
	for key, pct := range columns {
		if !columnKey.MatchString(key) {
			return nil, invalid("invalid column “{column}”", "column", key)
		}
		if pct <= 0 || pct > 100 {
			return nil, invalid("a column width must be between 0 and 100%")
		}
	}
	widths, err := s.PrintWidths(ctx)
	if err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		delete(widths, profile)
	} else {
		widths[profile] = columns
	}
	raw, _ := json.Marshal(widths)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		printWidthsKey, string(raw), now()); err != nil {
		return nil, err
	}
	return widths, nil
}

var columnKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,19}$`)

var printProfile = regexp.MustCompile(`^[a-z]{1,20}$`)
