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
		"Angels (Probe) - Robbie Williams.mp3":              {Live, ""},
		"Angels (Probe 12.05.2026) - Robbie Williams.mp3":   {Live, "12.05.2026"},
		"Angels - Zweitstimme Anna.mp3":                     {Voice, "Anna"},
		"Auftritte/Angels - Robbie Williams.mp3":            {Live, ""},
		"Angels (Karaoke) - Robbie Williams -1HT.mp3":       {Karaoke, "-1HT"},
		"Angels (Karaoke -1HT) - Robbie Williams.mp3":       {Karaoke, "-1HT"},
		"Angels (Zweitstimme) - Robbie Williams.mp3":        {Voice, ""},
		"Angels (Zweitstimme Anna) - Robbie Williams.mp3":   {Voice, "Anna"},
		"Angels (L) (Zweitstimme Anna -1HT) - X.mp3":        {Voice, "Anna -1HT"},
		"Angels - Robbie Williams Zweitstimme (Anna).mp3":   {Voice, "Anna"},
		"app:/Zweitstimmen/Angels - Robbie Williams.mp3":    {Voice, ""},
		"Angels (Rehearsal 2026-05-12) - X.mp3":             {Live, "2026-05-12"},
		"Angels (Rehearsal Room) - Robbie Williams.mp3":     {Live, ""},
		"Angels (Gig 2026-05-12) - Robbie Williams.mp3":     {Live, "2026-05-12"},
		"Gigs/Angels - Robbie Williams.mp3":                 {Live, ""},
		"Angels - Second Voice Anna.mp3":                    {Voice, "Anna"},
		"Angels (2nd Voice Anna) - Robbie Williams.mp3":     {Voice, "Anna"},
		"Angels (Harmonies) - Robbie Williams.mp3":          {Voice, ""},
		"Second Voices/Angels - Robbie Williams.mp3":        {Voice, ""},
		"Backing Tracks/Angels - Robbie Williams.mp3":       {Karaoke, ""},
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
		"Hallelujah (Live) - Pentatonix.mp3":                 {4}, // no such version in the repertoire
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

// The kind can stand behind the title, at the end or in the folder.
func TestMatchKinds(t *testing.T) {
	m := NewMatcher([]Song{
		{1, "Angels", "Robbie Williams", []string{"app:/Angels - Robbie Williams.mp3"}},
		{2, "Angels (L)", "Robbie Williams", []string{"app:/Angels - Robbie Williams.mp3"}},
		{3, "Africa", "Toto", nil},
		{4, "Axel F", "Harold", nil},
		{5, "Axel F (Instrumental)", "Harold", nil},
		{6, "Hello (Acoustic)", "Adele", nil},
		{7, "Hello", "Adele", nil},
		{8, "Halo (Acoustic)", "Beyonce", nil},
		{9, "Zombie", "The Cranberries", nil},
		{10, "Zombie", "Bad Wolves", nil},
		{11, "Down With It", "Somebody", nil},
	})
	for _, kind := range []string{"Probe", "Probe 12.05.2026", "Proberaum", "Auftritt", "Mitschnitt", "Karaoke", "Karaoke Version", "Playback",
		"Instrumental", "Zweitstimme", "Zweitstimme Anna", "Einzelstimme", "Stimmen", "Probe -1HT",
		"Rehearsal", "Rehearsal 2026-05-12", "Rehearsal Room", "Gig", "Gig 2026-05-12", "Backing Track", "Second Voice", "Second Voice Anna", "2nd Voice", "Single Voice", "Harmony", "Harmonies"} {
		for file, want := range map[string][]int64{
			"Angels (" + kind + ") - Robbie Williams.mp3":  {1, 2},
			"Robbie Williams - Angels (" + kind + ").mp3":  {1, 2},
			"Angels - Robbie Williams (" + kind + ").mp3":  {1, 2},
			"Africa (" + kind + ") - Toto.mp3":             {3},
			"Africa - Toto " + kind + ".mp3":               {3},
			"Africa (" + kind + ").mp3":                    {3},
			"Africa - " + kind + ".mp3":                    {3},
			"Angels (" + kind + ").mp3":                    {1, 2}, // as with the artist
			"Angels (L) (" + kind + ").mp3":                {2},
			"Hello (" + kind + ").mp3":                     {7},
			"Halo (" + kind + ").mp3":                      {8}, // the only version
			"Zombie (" + kind + ").mp3":                    nil, // not clear which
			"Hello (Acoustic) (" + kind + ") - Adele.mp3":  {6},
			"Hello (" + kind + ") - Adele -1HT.mp3":        {7},
			"Unknown (" + kind + ") - Robbie Williams.mp3": nil,
		} {
			if got := m.Match(file); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %v, want %v", file, got, want)
			}
		}
	}
	for file, want := range map[string][]int64{
		// The same name as the original, only the folder differs.
		"app:/Karaoke/Angels - Robbie Williams.mp3":      {1, 2},
		"app:/Zweitstimmen/Angels - Robbie Williams.mp3": {1, 2},
		"Lite/Zweitstimmen/Africa - Toto.mp3":            {3},
		"Karaoke/Angels.mp3":                             {1, 2},
		"Zweitstimmen/Africa.mp3":                        {3},
		"Proben/Africa.mp3":                              {3},
		"Probe 12-05 Africa.wav":                         {3},
		"Down With It (Karaoke).mp3":                     {11},
		"app:/Lite/Angels - Robbie Williams.mp3":         nil, // a copy
		"Axel F (Instrumental) - Harold.mp3":             {5}, // part of the title
		"Axel F (Karaoke) - Harold.mp3":                  {4},
	} {
		if got := m.Match(file); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", file, got, want)
		}
	}
}

// A version that is not in the repertoire belongs to the song without a version.
func TestMatchUnknownVersion(t *testing.T) {
	m := NewMatcher([]Song{
		{1, "Angels", "Robbie Williams", []string{"Angels - Robbie Williams.mp3"}},
		{2, "Angels (L)", "Robbie Williams", []string{"Angels - Robbie Williams.mp3"}},
		{3, "Hello", "Adele", nil},
		{4, "Hello (Acoustic)", "Adele", nil},
		{5, "Halo (Duett)", "Beyonce", nil},
		{6, "Zombie", "The Cranberries", nil},
		{7, "Walk (Kwabs)", "Kwabs", nil},
		{8, "Walk (Pantera)", "Pantera", nil},
		{9, "Heavy", "Linkin Park (Rock Cover)", nil},
	})
	for file, want := range map[string][]int64{
		"Angels (Duett) - Robbie Williams.mp3":           {1},
		"Robbie Williams - Angels (Akustik).mp3":         {1},
		"Angels (Akustik).mp3":                           {1},
		"Angels (Akustik) - Robbie Williams -1HT.mp3":    {1},
		"Angels (Duett) (Karaoke) - Robbie Williams.mp3": {1},
		"Angels (Duett) (Probe 12.05.2026).mp3":          {1},
		"Karaoke/Angels (Duett).mp3":                     {1},
		"Angels (Piano) - Robbie Williams.mp3":           {1},
		"Angels (L) - Robbie Williams.mp3":               {2},
		"Hello (Duett) - Adele.mp3":                      {3},
		"Hello (Akustik) - Adele.mp3":                    {4}, // the version, in the other language
		"Hello (Akustik).mp3":                            {4},
		"Hello (Akustik) (Karaoke).mp3":                  {4},
		"Halo (Duet) - Beyonce.mp3":                      {5},
		"Halo (Akustik) - Beyonce.mp3":                   nil, // there is only another version
		"Zombie (Bad Wolves).mp3":                        nil, // may be another song
		"Zombie (Bad Wolves) (Karaoke).mp3":              nil,
		"Zombie (Akustik) - Bad Wolves.mp3":              nil,
		"Heavy (Duett) - Linkin Park.mp3":                {9},
		"Walk (Akustik).mp3":                             nil,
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
