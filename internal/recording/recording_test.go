package recording

import (
	"reflect"
	"testing"
)

func TestGuess(t *testing.T) {
	for file, want := range map[string][2]string{
		"Angels - Robbie Williams.mp3":                      {Original, ""},
		"Angels - Robbie Williams -1HT.mp3":                 {Transposed, "-1HT"},
		"Shut Up And Dance +2HT":                            {Transposed, "+2HT"},
		"Whitesnake (live).MP3":                             {Original, ""},
		"Karaokeversionen/Hot N Cold (Katy Perry).mp3":      {Karaoke, ""},
		"Karaoke/Bring Me -1HT - Playback.mp3":              {Karaoke, "-1HT"},
		"XMAS/Hallelujah Stimmen/Hallelujah (AVI) -1HT.mp3": {Voice, "AVI -1HT"},
		"Zweitstimmen/Need You Now (Male Part Only).mp3":    {Voice, "Male Part Only"},
		"Proberaum/Africa.mp3":                              {Live, ""},
		"Probe 12-05 Africa.wav":                            {Live, ""},
		`Lite\Creep (Acoustic) - Radiohead +3HT.mp3`:        {Transposed, "+3HT"},
		"99 Luftballons - Nena.mp3":                         {Original, ""},
	} {
		kind, label := Guess(file)
		if kind != want[0] || label != want[1] {
			t.Errorf("%s: %s %q, want %v", file, kind, label, want)
		}
	}
}

func TestMatch(t *testing.T) {
	m := NewMatcher([]Song{
		{1, "Angels", "Robbie Williams", []string{"Angels - Robbie Williams -1HT"}},
		{2, "Angels (L)", "Robbie Williams", []string{"Angels - Robbie Williams -1HT"}},
		{3, "What's Up", "4 Non Blondes", nil},
		{4, "Hallelujah", "Pentatonix", []string{"XMAS/Hallelujah - Pentatonix.mp3"}},
		{5, "Zombie", "The Cranberries", nil},
		{6, "Zombie", "Bad Wolves", nil},
		{7, "Atemlos", "Helene", []string{"Atemlos durch die Nacht +1HT (C-Dur)"}},
		{8, "Halleluja", "Our Band", []string{"Halleluja - Choir"}},
	})
	for file, want := range map[string][]int64{
		"Angels - Robbie Williams.mp3":                       {1, 2}, // both versions use the same recordings
		"Lite/Angels - Robbie Williams -1HT.mp3":             nil,    // a copy of what they have
		"4 Non Blondes - Whats Up.mp3":                       {3},
		"Karaoke/What's Up - KaraokeVersion (4 Non Blondes)": {3},
		"Stimmen/Hallelujah (AVI) - Pentatonix Einzelstimme": {4},
		"Hallelujah (Live) - Pentatonix.mp3":                 nil, // another version of the song
		"Whats Up.mp3":                                       {3},
		"Zombie.mp3":                                         nil, // not clear which
		"Zombie - Bad Wolves -2HT.mp3":                       {6},
		"Atemlos durch die Nacht.mp3":                        {7},
		"Stimmen/Halleluja (ALTO) - Choir Einzelstimme.mp3":  {8},
		"-1HT.mp3": nil,
	} {
		if got := m.Match(file); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", file, got, want)
		}
	}
}

func TestSemitones(t *testing.T) {
	for in, want := range map[string]int{"-1HT": -1, "+2HT": 2, "−3 HT": -3, " - 1 HT ": -1, "": 0, "?": 0, "Capo 1": 0, "-1HT/+2HT": 0, "-13HT": 0, "1HT": 0} {
		if got := Semitones(in); got != want {
			t.Errorf("%q: %d, want %d", in, got, want)
		}
	}
}
