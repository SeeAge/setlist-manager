package server

import (
	"context"
	"encoding/json"
	"os"

	"github.com/SeeAge/setlist-manager/internal/lyrics"
)

// ColorRule maps a singer name prefix or a guitar tuning to a color.
type ColorRule struct {
	Match string `json:"match"`
	Color string `json:"color"`
}

// StageSettings are the display settings (SVSettings of the MAUI app).
type StageSettings struct {
	// Singers: an entry whose Singer starts with Match is shown in Color.
	Singers []ColorRule `json:"singers"`
	// Guitars: an entry whose Guitar equals Match gets Color as background.
	Guitars []ColorRule `json:"guitars"`
	// Lyrics colors (voices and persons) from the database; the stage caches them offline.
	Voices  []lyrics.Voice       `json:"voices,omitempty"`
	Persons []lyrics.PersonColor `json:"persons,omitempty"`
	// PrintMulti: print color of titles with several singers (Duett, Alle).
	PrintMulti string `json:"printMulti,omitempty"`
	// Columns of the setlist per live view (buehne, metronom, keyboard), chosen by the band; none = standard.
	Columns map[string][]string `json:"columns,omitempty"`
}

// stageSettings adds the columns of the live views and the colors from the database to the file settings. Persons with a color
// replace the singer rules of the file, so a color is changed in one place (#/personen).
func stageSettings(ctx context.Context, cfg Band) (StageSettings, error) {
	s := cfg.Settings
	if cfg.Editor != nil {
		columns, err := cfg.Editor.StageColumns(ctx)
		if err != nil {
			return s, err
		}
		s.Columns = columns
	}
	if cfg.Texts == nil {
		return s, nil
	}
	c, err := cfg.Texts.Colors(ctx)
	if err != nil {
		return s, err
	}
	s.Voices, s.Persons, s.PrintMulti = c.Voices, c.Persons, c.PrintMulti
	var singers []ColorRule
	for _, p := range c.Persons {
		if p.Color != "" {
			singers = append(singers, ColorRule{Match: p.Name, Color: p.Color})
		}
	}
	if len(singers) > 0 {
		s.Singers = singers
	}
	return s, nil
}

// DefaultSettings are the guitar colors; SV_SETTINGS can replace them.
func DefaultSettings() StageSettings {
	return StageSettings{
		Singers: []ColorRule{}, // colors belong to the persons, see stageSettings
		Guitars: []ColorRule{
			{"E", "#00FFFF"}, {"Es", "#FFA500"}, {"DD", "#1E90FF"}, {"DDs", "#FFFF00"},
			// D and A as in the conditional formatting of the setlist sheet.
			{"D", "#42E300"}, {"A", "#FF5200"},
		},
	}
}

// LoadSettings reads settings from a JSON file; a missing file gives the defaults.
func LoadSettings(path string) (StageSettings, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) || path == "" {
		return DefaultSettings(), nil
	}
	if err != nil {
		return StageSettings{}, err
	}
	s := DefaultSettings()
	if err := json.Unmarshal(data, &s); err != nil {
		return StageSettings{}, err
	}
	return s, nil
}
