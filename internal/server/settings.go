package server

import (
	"context"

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
	// Columns per live view (vocals, metronome, keyboard) and table (repertoire, gigs), chosen by the band; none = standard.
	Columns map[string][]string `json:"columns,omitempty"`
}

// stageSettings returns the guitar colors with the columns of the live views and the colors of voices and persons from the database.
func stageSettings(ctx context.Context, cfg Band) (StageSettings, error) {
	s := StageSettings{Singers: []ColorRule{}, Guitars: guitarColors}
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
	for _, p := range c.Persons {
		if p.Color != "" {
			s.Singers = append(s.Singers, ColorRule{Match: p.Name, Color: p.Color})
		}
	}
	return s, nil
}

// guitarColors has the background for each guitar tuning.
var guitarColors = []ColorRule{
	{"E", "#00FFFF"}, {"Es", "#FFA500"}, {"DD", "#1E90FF"}, {"DDs", "#FFFF00"},
	// D and A as in the conditional formatting of the setlist sheet.
	{"D", "#42E300"}, {"A", "#FF5200"},
}
