// Package recording knows the kinds of recordings a song can have and guesses kind and song from file names.
package recording

import (
	"path"
	"regexp"
	"slices"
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
	voiceRE   = regexp.MustCompile(`(?i)zweitstimm|einzelstimm|\bstimmen\b|\b(?:second|2nd|single) (?:voices?|vocals?)\b|\bharmon(?:y|ies)\b|\bpart only\b`)
	karaokeRE = regexp.MustCompile(`(?i)karaoke|playback|backing track|\binstrumental\b`)
	liveRE    = regexp.MustCompile(`(?i)\bproben?\b|proberaum|\brehearsals?\b|\bauftritte?\b|\bgigs?\b|mitschnitt`)
	// Words that describe the recording, not the song.
	noiseRE = regexp.MustCompile(`(?i)karaoke\s?version(en)?|karaoke|zoom|playback|backing (track|vocals)|einzelstimmen?|zweitstimmen?|\bwith\b|\b(fe)?male part only\b|\b[a-h](is|es|s)?[- ](dur|moll|major|minor)\b`)
	// The same for the words in front of a date or name: "(Probe 12.05.)", "(Zweitstimme Anja)".
	kindWordRE = regexp.MustCompile(`(?i)zweitstimmen?|einzelstimmen?|\bstimmen\b|\b(?:second|2nd|single) (?:voices?|vocals?)\b|\bharmon(?:y|ies)\b|\bproben?\b|proberaum|\brehearsals?(?: room)?\b|\bauftritte?\b|\bgigs?\b|mitschnitte?|\binstrumental\b`)
	// A part of the name that starts with such a word: "Angels - Zweitstimme Anna".
	kindPartRE = regexp.MustCompile(`(?i)\s[-–—]+\s+((?:zweitstimm|einzelstimm|stimmen\b|(?:second|2nd|single) (?:voices?|vocals?)\b|harmon(?:y|ies)\b|karaoke|playback|backing track|instrumental\b|proben?\b|proberaum|rehearsals?\b|auftritte?\b|gigs?\b|mitschnitt)[^()]*?)(\s[-–—]+\s|$)`)
	// Brackets that tell the version of a song, not who sings it.
	versionRE = regexp.MustCompile(`(?i)^\((duett?|akustik|akustisch|acoustic|unplugged|live|remix|edit|short|kurz|lang|.*\bversion)\b`)
	dateRE    = regexp.MustCompile(`\b\d{1,4}[-.]\d{1,2}([-.](\d{4}|\d{1,2})?)?`)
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
		if label = addition(name, voiceRE); label == "" {
			label = addition(name, parensRE)
		}
		return Voice, strings.TrimSpace(label + " " + shift)
	case karaokeRE.MatchString(file):
		return Karaoke, shift
	case liveRE.MatchString(file):
		return Live, strings.TrimSpace(addition(name, liveRE) + " " + shift)
	case shift != "":
		return Transposed, shift
	}
	return Original, ""
}

// addition returns what the first brackets that match re say besides the kind and the pitch: "Anja" for
// "(Zweitstimme Anja)", "" for "(Zweitstimme)".
func addition(name string, re *regexp.Regexp) string {
	name = bracketKind(name)
	for _, m := range parensRE.FindAllStringSubmatch(name, -1) {
		if !re.MatchString(m[0]) {
			continue
		}
		s := kindWordRE.ReplaceAllString(shiftRE.ReplaceAllString(m[1], " "), " ")
		if s = strings.Trim(strings.Join(strings.Fields(s), " "), " -–,:"); s != "" {
			return s
		}
	}
	return ""
}

// bracketKind writes "Angels - Zweitstimme Anna" as "Angels (Zweitstimme Anna)".
func bracketKind(name string) string { return kindPartRE.ReplaceAllString(name, " ($1)$2") }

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
		if en := sameWord[f]; en != "" {
			f = en
		}
		w[f] = true
	}
	return w
}

// sameWord: German and English additions of a version are the same.
var sameWord = map[string]string{"duett": "duet", "akustik": "acoustic", "akustisch": "acoustic"}

func fileWords(file string) words {
	return wordsOf(noiseRE.ReplaceAllString(shiftRE.ReplaceAllString(stem(file), " "), " "))
}

func kindInName(s string) bool {
	return voiceRE.MatchString(s) || karaokeRE.MatchString(s) || liveRE.MatchString(s)
}

// songWords are the words of the file name without what tells the kind of recording. Brackets with such a word are
// left out as a whole: "Angels (Probe 12.05.) - Robbie Williams" is "Angels - Robbie Williams".
func songWords(file, kind string) words {
	name := parensRE.ReplaceAllStringFunc(bracketKind(stem(file)), func(s string) string {
		if kindInName(s) {
			return " "
		}
		return s
	})
	if kind == Live {
		name = dateRE.ReplaceAllString(name, " ")
	}
	return fileWords(kindWordRE.ReplaceAllString(name, " "))
}

// songText are the words of a title, without "with" as in fileWords.
func songText(s string) words {
	w := wordsOf(s)
	if len(w) > 1 {
		delete(w, "with")
	}
	return w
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
	bare        words // title without what stands in brackets
	fullBare    words // title and artist without what stands in brackets
	files       []words
	names       map[string]bool // see copyKey
}

// copyKey is the same for copies of a file in other folders. "Karaoke/Angels.mp3" is no copy of "Angels.mp3".
func copyKey(file string) string {
	kind, _ := Guess(file)
	return kind + "/" + strings.ToLower(stem(file))
}

// NewMatcher prepares the songs for Match.
func NewMatcher(songs []Song) *Matcher {
	m := &Matcher{}
	for _, s := range songs {
		x := matchSong{id: s.ID, title: songText(s.Title), bare: songText(unbracketed(s.Title)), fullBare: songText(unbracketed(s.Title) + " " + unbracketed(s.Artist)), full: songText(s.Title + " " + s.Artist), names: map[string]bool{}}
		for _, f := range s.Files {
			x.files = append(x.files, fileWords(f))
			x.names[copyKey(f)] = true
		}
		m.songs = append(m.songs, x)
	}
	return m
}

// Match returns the songs file is a further recording of, by its name; none when it is not clear.
// Songs that have a file of the same name already (a copy in another folder) are left out.
func (m *Matcher) Match(file string) []int64 {
	kind, _ := Guess(file)
	w, song, name := fileWords(file), songWords(file, kind), copyKey(file)
	sameFile := func(w words) func(s matchSong) bool {
		return func(s matchSong) bool { return slices.ContainsFunc(s.files, w.equal) }
	}
	sameSong := func(w words) func(s matchSong) bool {
		return func(s matchSong) bool { return s.full.equal(w) }
	}
	sameTitle := func(w words) func(s matchSong) bool {
		return func(s matchSong) bool { return s.title.equal(w) }
	}
	// The clearest rule that finds something decides.
	extra := kind == Voice || kind == Karaoke || kind == Live
	sameBare := func(s matchSong) bool { return extra && s.bare.equal(song) }
	// "Angels (Duett)" is a recording of "Angels" if there is no such version: the song without a version, never another version.
	plain := songWords(parensRE.ReplaceAllString(stem(file), " "), kind)
	isPlain := func(s matchSong) bool { return s.title.equal(s.bare) }
	// Without the artist, unknown brackets may name one: "Zombie (Bad Wolves)".
	onlyVersion := true
	for _, b := range parensRE.FindAllString(bracketKind(stem(file)), -1) {
		onlyVersion = onlyVersion && (versionRE.MatchString(b) || kindInName(b))
	}
	// With all words first, as "Probe" or "Instrumental" may be part of the title.
	const fromFiles = 2 // the first rules compare with files, which several versions of a song can share
	const versions = 6  // the title alone means all versions of a song if they share a file
	rules := []func(s matchSong) bool{
		sameFile(w), sameFile(song),
		sameSong(w), sameSong(song),
		func(s matchSong) bool { return isPlain(s) && (s.fullBare.equal(plain) || sameFile(plain)(s)) },
		func(s matchSong) bool {
			return extra && (s.full.in(w) || slices.ContainsFunc(s.files, func(f words) bool { return f.in(w) }))
		},
		sameBare,
		sameTitle(w), sameTitle(song),
		sameBare, // e.g. "Hello" if there is only "Hello (Acoustic)"
		func(s matchSong) bool { return onlyVersion && isPlain(s) && s.title.equal(plain) },
	}
	for i, rule := range rules {
		var ids []int64
		var hits []matchSong
		for _, s := range m.songs {
			if rule(s) {
				hits = append(hits, s)
				ids = append(ids, s.id)
			}
		}
		if i == versions && (len(hits) < 2 || !shareFile(hits)) {
			continue
		}
		if slices.ContainsFunc(hits, func(s matchSong) bool { return s.names[name] }) {
			return nil
		}
		if len(ids) == 1 || len(ids) > 1 && (i < fromFiles || i == versions) {
			return ids
		}
		if len(ids) > 1 {
			return nil
		}
	}
	return nil
}

// shareFile reports whether all songs have a file in common with the first one.
func shareFile(songs []matchSong) bool {
	for _, s := range songs[1:] {
		if !slices.ContainsFunc(s.files, func(f words) bool { return slices.ContainsFunc(songs[0].files, f.equal) }) {
			return false
		}
	}
	return true
}
