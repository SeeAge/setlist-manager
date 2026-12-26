package recording

import "testing"

func TestTags(t *testing.T) {
	songs := []Song{
		{ID: 1, Title: "Angels", Artist: "Robbie Williams", Files: []string{"Angels - Robbie Williams.mp3"}},
		{ID: 2, Title: "Purple Rain", Artist: "Prince"},
		{ID: 3, Title: "Rock Medley", Artist: "The Band", Files: []string{"Rock Medley (A, B) -2HT.mp3"}},
		{ID: 4, Title: "Walk", Artist: "Kwabs", Files: []string{"Kwabs - Walk (Cover by Angels).mp3"}},
	}
	n := NewNamer(songs, []string{"Angels - Robbie Williams.mp3"})
	for file, want := range map[string][2]string{
		"app:/Lite/Angels - Robbie Williams -1HT.mp3": {"Angels -1HT", "Robbie Williams"},
		"Robbie Williams - Angels + 2 ht.mp3":         {"Angels +2HT", "Robbie Williams"},
		"Angels -1HT - Robbie Williams (2).mp3":       {"Angels -1HT", "Robbie Williams"},
		"Purple Rain - Prince (short) -1HT (2).mp3":   {"Purple Rain (short) -1HT", "Prince"},
		"Purple Rain – Prince (feat. X).mp3":          {"Purple Rain", "Prince (feat. X)"},
		"Angels - Robbie Williams - Karaoke.mp3":      {"Angels (Karaoke)", "Robbie Williams"},
		"Angels (Karaoke) - Robbie Williams.mp3":      {"Angels (Karaoke)", "Robbie Williams"},
		"Robbie Williams - Angels (Probe) -1HT.mp3":   {"Angels (Probe) -1HT", "Robbie Williams"},
		"Purple Rain (Karaoke) -1HT.mp3":              {"Purple Rain (Karaoke) -1HT", "Prince"},
		"Purple Rain - Probe.mp3":                     {"Purple Rain (Probe)", "Prince"},
		"Purple Rain - Zweitstimme Anna.mp3":          {"Purple Rain (Zweitstimme Anna)", "Prince"},
		"Purple Rain - Second Voice Anna.mp3":         {"Purple Rain (Second Voice Anna)", "Prince"},
		"Purple Rain (Gig 2026-05-12).mp3":            {"Purple Rain (Gig 2026-05-12)", "Prince"},
		"Somebody - Harmony Hall.mp3":                 {"Somebody", "Harmony Hall"},
		"Purple Rain (Akustik).mp3":                   {"Purple Rain (Akustik)", "Prince"},
		"Nothing (Karaoke).mp3":                       {},
		"Rock Medley (A, B) -2HT.mp3":                 {"Rock Medley (A, B) -2HT", "The Band"},
		"Kwabs - Walk (Cover by Angels).mp3":          {"Walk (Cover by Angels)", "Kwabs"},
		"Unknown - Nobody.mp3":                        {"Unknown", "Nobody"}, // as most files
		"Track01.mp3":                                 {},
		"-1HT.mp3":                                    {},
	} {
		title, artist, ok := n.Tags(file, file)
		if title != want[0] || artist != want[1] || ok != (title != "") {
			t.Errorf("%s: %q %q %v", file, title, artist, ok)
		}
	}
	n = NewNamer(songs, []string{"Robbie Williams - Angels.mp3"})
	if title, artist, _ := n.Tags("Nobody - Unknown.mp3", "Nobody - Unknown.mp3"); title != "Unknown" || artist != "Nobody" {
		t.Errorf("artist first: %q %q", title, artist)
	}
}
