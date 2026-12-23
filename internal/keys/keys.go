// Package keys compares the musical keys of the repertoire ("Gm", "Es", "fis", "Am, Eb, G"), so the
// keyboarder sees how far to transpose when a sheet is written in another key than the song is played
// in. Keys are the sounding ones: a song played with "-1HT" on a guitar tuned
// to Es has the key Eb, not E.
package keys

import (
	"regexp"
	"strings"
)

// Key is a parsed key: semitones above C and major/minor.
type Key struct {
	Tone  int
	Minor bool
}

var keyRE = regexp.MustCompile(`^([A-Ha-h])(is|es|s|#|♯|b|♭)?[ -]?(m|min|moll|Moll|dur|Dur|maj)?$`)

var tones = map[string]int{"c": 0, "d": 2, "e": 4, "f": 5, "g": 7, "a": 9, "b": 10, "h": 11}

// Parse reads a key as written in the repertoire. German names: H is the note below C, B and Bb are the
// one below H. A lower case letter without suffix is minor ("fis"). Of several keys ("Am, Eb, G") the
// first one counts: all of them move by the same number of semitones.
func Parse(s string) (Key, bool) {
	if i := strings.IndexAny(s, ",/;"); i >= 0 {
		s = s[:i]
	}
	m := keyRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Key{}, false
	}
	letter := strings.ToLower(m[1])
	k := Key{Tone: tones[letter], Minor: m[1] == letter}
	switch m[2] {
	case "is", "#", "♯":
		k.Tone++
	case "es", "s", "b", "♭":
		if m[2] == "s" && letter != "e" && letter != "a" { // only "Es" and "As"
			return Key{}, false
		}
		if letter != "b" { // "Bb" is the same as "B"
			k.Tone--
		}
	}
	switch strings.ToLower(m[3]) {
	case "m", "min", "moll":
		k.Minor = true
	case "dur", "maj":
		k.Minor = false
	}
	k.Tone = (k.Tone + 12) % 12
	return k, true
}

// Transpose returns the semitones to set on the keyboard (-5 to +6) so that a sheet written in the key
// sheet sounds in the key played. ok is false when a key is missing or unreadable, or when one is major
// and the other minor (except for relative keys such as G and Em, which share their notes).
func Transpose(sheet, played string) (semitones int, ok bool) {
	s, ok1 := Parse(sheet)
	p, ok2 := Parse(played)
	if !ok1 || !ok2 {
		return 0, false
	}
	if s.Minor != p.Minor {
		return 0, s.relativeMajor() == p.relativeMajor()
	}
	d := (p.Tone - s.Tone + 12) % 12
	if d > 6 {
		d -= 12
	}
	return d, true
}

func (k Key) relativeMajor() int {
	if k.Minor {
		return (k.Tone + 3) % 12
	}
	return k.Tone
}
