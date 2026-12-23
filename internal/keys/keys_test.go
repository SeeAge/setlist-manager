package keys

import "testing"

func TestTranspose(t *testing.T) {
	for _, c := range []struct {
		sheet, played string
		want          int
		ok            bool
	}{
		// From the repertoire: the same songs with their two sets of singers.
		{"E", "Es", -1, true},    // Sex On Fire, -1HT
		{"fis", "e", -2, true},   // Hold the line, -2HT
		{"G", "F", -2, true},     // Here I Go Again, -2HT
		{"Em", "Ebm", -1, true},  // Nothing Else Matters, -1HT
		{"Am", "G#m", -1, true},  // I Will Survive, -1HT
		{"Eb", "E", 1, true},     // Black Velvet, +1HT
		{"H", "Es", 4, true},     // Shut Up And Dance, -2HT and +2HT
		{"Am", "Gm", -2, true},   //
		{"Gis", "Ab", 0, true},   // same key, other name
		{"Cism", "C#m", 0, true}, //
		{"Bbm", "b", 0, true},    //
		{"Bb", "B", 0, true},     // German B
		{"C", "H", -1, true},     // the short way round
		{"C", "F#", 6, true},     //
		{"As", "A", 1, true},     //
		{"Am, Eb, G", "Gm, Db, F", -2, true},
		{"G", "Em", 0, true}, // relative keys
		{"E", "Em", 0, false},
		{"", "Em", 0, false},
		{"E", "?", 0, false},
		{"Gs", "G", 0, false},
	} {
		if got, ok := Transpose(c.sheet, c.played); got != c.want || ok != c.ok {
			t.Errorf("Transpose(%q, %q) = %d, %v, want %d, %v", c.sheet, c.played, got, ok, c.want, c.ok)
		}
	}
}
