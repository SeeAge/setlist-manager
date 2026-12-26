// Package recording knows the kinds of recordings a song can have and guesses kind and song from file names.
package recording

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Kinds of recordings, in the order of the columns on the audio page.
const (
	Original   = "original"
	Transposed = "transposed" // the original in the key of the band
	Live       = "live"       // from a rehearsal or gig
	Karaoke    = "karaoke"
	Voice      = "voice" // second voice, single voices
)

// Kinds in the order of the columns on the audio page.
var Kinds = []string{Original, Transposed, Live, Karaoke, Voice}

// Valid reports whether kind is one of Kinds.
func Valid(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

var (
	shiftRE   = regexp.MustCompile(`(?i)[+-]\s?\d{1,2}\s?HT\b`) // "-1HT": semitones, as written in the repertoire
	parensRE  = regexp.MustCompile(`\(([^)]*)\)`)
	voiceRE   = regexp.MustCompile(`(?i)zweitstimm|einzelstimm|\bstimmen\b|second voice|\bharmony\b|\bpart only\b`)
	karaokeRE = regexp.MustCompile(`(?i)karaoke|playback|backing track|\binstrumental\b`)
	liveRE    = regexp.MustCompile(`(?i)\bprobe\b|proberaum|\brehearsal\b|\bauftritt\b|mitschnitt`)
	// Words that describe the recording, not the song.
	noiseRE = regexp.MustCompile(`(?i)karaoke\s?version(en)?|karaoke|zoom|playback|backing (track|vocals)|einzelstimmen?|zweitstimmen?|\bwith\b|\b(fe)?male part only\b|\b[a-h](is|es|s)?[- ](dur|moll|major|minor)\b`)
)

var pitchRE = regexp.MustCompile(`(?i)^\s*([+-]\s?\d{1,2})\s?HT\s*$`)

// Semitones reads the pitch of a cast ("-1HT"); 0 if it says something else ("Capo 1", "?") or is out of range.
func Semitones(pitch string) int {
	m := pitchRE.FindStringSubmatch(strings.ReplaceAll(pitch, "−", "-"))
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(strings.ReplaceAll(m[1], " ", ""))
	if err != nil || n < -12 || n > 12 {
		return 0
	}
	return n
}

var unshiftedRE = regexp.MustCompile(`(?i)^\s*(capo\s*\d*|[+-]?0(\s?HT)?)\s*$`)

// CastShift reads how many semitones above the original a cast plays: "-1HT", also with "Capo 1" behind it. A capo
// alone is about how the guitar plays, the song sounds as in the original. ok is false if it says something else or nothing.
func CastShift(pitch string) (semitones int, ok bool) {
	pitch = strings.ReplaceAll(pitch, "−", "-")
	if unshiftedRE.MatchString(pitch) {
		return 0, true
	}
	return shiftIn(pitch)
}

// FileShift reads the same of a recording from its label or file name. Without a note only an original is known to be unshifted.
func FileShift(kind, label, file string) (semitones int, ok bool) {
	if n, ok := shiftIn(strings.ReplaceAll(label, "−", "-")); ok {
		return n, true
	}
	if n, ok := shiftIn(strings.ReplaceAll(stem(file), "−", "-")); ok {
		return n, true
	}
	return 0, kind == Original
}

func shiftIn(s string) (int, bool) {
	m := shiftRE.FindString(s)
	if m == "" {
		return 0, false
	}
	n, err := strconv.Atoi(strings.ReplaceAll(m[:len(m)-len("HT")], " ", ""))
	return n, err == nil
}

// Guess tells from the path of a file which kind of recording it is, and a label ("-1HT") that tells several
// of the same kind apart. A "(live)" in the name does not count: that is usually a published live version.
func Guess(file string) (kind, label string) {
	name := stem(file)
	shift := strings.Join(strings.Fields(shiftRE.FindString(name)), "")
	switch {
	case voiceRE.MatchString(file):
		if m := parensRE.FindStringSubmatch(name); m != nil {
			label = strings.TrimSpace(m[1])
		}
		return Voice, strings.TrimSpace(label + " " + shift)
	case karaokeRE.MatchString(file):
		return Karaoke, shift
	case liveRE.MatchString(file):
		return Live, shift
	case shift != "":
		return Transposed, shift
	}
	return Original, ""
}

func stem(file string) string {
	name := path.Base(strings.ReplaceAll(file, `\`, "/"))
	switch strings.ToLower(path.Ext(name)) {
	case ".mp3", ".m4a", ".aac", ".ogg", ".opus", ".wav", ".flac":
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	return name
}

// Song is what Match compares file names with.
type Song struct {
	ID     int64
	Title  string
	Artist string
	Files  []string // recordings it already has
}

type words map[string]bool

func wordsOf(s string) words {
	s = strings.NewReplacer("'", "", "’", "", "´", "", "`", "").Replace(strings.ToLower(s))
	w := words{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		w[f] = true
	}
	return w
}

func fileWords(file string) words {
	return wordsOf(noiseRE.ReplaceAllString(shiftRE.ReplaceAllString(stem(file), " "), " "))
}

func (w words) in(o words) bool {
	for k := range w {
		if !o[k] {
			return false
		}
	}
	return len(w) > 0
}

func (w words) equal(o words) bool { return len(w) == len(o) && w.in(o) }

// Matcher finds the songs a file belongs to.
type Matcher struct{ songs []matchSong }

type matchSong struct {
	id          int64
	title, full words
	files       []words
	names       map[string]bool
}

// NewMatcher prepares the songs for Match.
func NewMatcher(songs []Song) *Matcher {
	m := &Matcher{}
	for _, s := range songs {
		x := matchSong{id: s.ID, title: wordsOf(s.Title), full: wordsOf(s.Title + " " + s.Artist), names: map[string]bool{}}
		for _, f := range s.Files {
			x.files = append(x.files, fileWords(f))
			x.names[strings.ToLower(stem(f))] = true
		}
		m.songs = append(m.songs, x)
	}
	return m
}

// Match returns the songs file is a further recording of, by its name; none when it is not clear.
// Songs that have a file of the same name already (a copy in another folder) are left out.
func (m *Matcher) Match(file string) []int64 {
	w, name := fileWords(file), strings.ToLower(stem(file))
	kind, _ := Guess(file)
	// The clearest rule that finds something decides.
	rules := []func(s matchSong) bool{
		func(s matchSong) bool {
			for _, f := range s.files {
				if f.equal(w) {
					return true
				}
			}
			return false
		},
		func(s matchSong) bool { return s.full.equal(w) },
		func(s matchSong) bool {
			if kind != Voice && kind != Karaoke {
				return false
			}
			for _, f := range s.files {
				if f.in(w) {
					return true
				}
			}
			return s.full.in(w)
		},
		func(s matchSong) bool { return s.title.equal(w) },
	}
	for i, rule := range rules {
		var ids []int64
		for _, s := range m.songs {
			if rule(s) {
				if s.names[name] {
					return nil
				}
				ids = append(ids, s.id)
			}
		}
		if len(ids) == 1 || len(ids) > 1 && i == 0 {
			return ids
		}
		if len(ids) > 1 {
			return nil
		}
	}
	return nil
}
