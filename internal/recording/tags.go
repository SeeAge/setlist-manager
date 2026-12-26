package recording

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Namer reads title and artist of a recording from its file name: "Angels - Robbie Williams -1HT" gives
// "Angels -1HT" and "Robbie Williams". Whether the title or the artist comes first is told by the songs of the band.
type Namer struct {
	titles, artists map[string]bool
	songs           map[string][]Song // by file
	matcher         *Matcher
	byID            map[int64]Song
	artistFirst     bool // in most files; decides when a name alone does not tell
}

var (
	dashRE    = regexp.MustCompile(`\s+[-–—]+\s+`)
	numberRE  = regexp.MustCompile(`\s*\(\d\)$`) // added by an upload whose name was taken
	addedRE   = regexp.MustCompile(`^(.*\S)\s*(\([^()]*\))$`)
	featureRE = regexp.MustCompile(`(?i)^\((feat|ft|with|mit)\b`)
)

// NewNamer prepares the songs of the band; files are all its files.
func NewNamer(songs []Song, files []string) *Namer {
	n := &Namer{titles: map[string]bool{}, artists: map[string]bool{}, songs: map[string][]Song{}, matcher: NewMatcher(songs), byID: map[int64]Song{}}
	for _, s := range songs {
		n.byID[s.ID] = s
		n.titles[plain(unbracketed(s.Title))] = true
		n.artists[plain(unbracketed(s.Artist))] = true
		for _, f := range s.Files {
			n.songs[f] = append(n.songs[f], s)
		}
	}
	delete(n.titles, "")
	delete(n.artists, "")
	balance := 0
	for _, f := range files {
		if parts, _ := split(f); len(parts) > 1 {
			balance += n.order(parts, n.songs[f])
		}
	}
	n.artistFirst = balance < 0
	return n
}

// Tags returns title and artist for the file. name is the name to read, usually file itself, or the one it will get.
// ok is false if the name does not tell both and no song of the file helps.
func (n *Namer) Tags(file, name string) (title, artist string, ok bool) {
	parts, shift := split(name)
	songs := n.songs[file]
	// "Angels - Karaoke", "Angels - Zweitstimme Anna": no artist
	if len(parts) == 2 && kindPartRE.MatchString(" - "+parts[1]) && !n.titles[plain(parts[1])] && !n.artists[plain(parts[1])] &&
		(n.titles[plain(unbracketed(parts[0]))] || len(songWords(parts[1], "")) == 0) {
		parts = []string{parts[0] + " (" + parts[1] + ")"}
	}
	switch len(parts) {
	case 0:
		return "", "", false
	case 1: // e.g. a medley, or "Angels (Karaoke)"
		if len(songs) == 0 {
			for _, id := range n.matcher.Match(name) {
				songs = append(songs, n.byID[id])
			}
		}
		for _, s := range songs {
			if s.Artist == "" || artist != "" && artist != s.Artist {
				return "", "", false
			}
			artist = s.Artist
		}
		if artist == "" {
			return "", "", false
		}
		title = parts[0]
	default:
		order := n.order(parts, songs)
		title, artist = parts[0], parts[1]
		if order < 0 || order == 0 && n.artistFirst {
			title, artist = artist, title
		}
		// "Purple Rain - Prince (short)": that says something about the recording, not about the artist.
		if m := addedRE.FindStringSubmatch(artist); m != nil && !n.artists[plain(artist)] && !featureRE.MatchString(m[2]) {
			artist, title = m[1], title+" "+m[2]
		}
		for _, p := range parts[2:] {
			title += " (" + p + ")"
		}
	}
	if shift != "" {
		title += " " + shift
	}
	return title, artist, true
}

// split takes a file name apart at its dashes and returns the pitch ("-1HT") on its own.
func split(file string) (parts []string, shift string) {
	name := numberRE.ReplaceAllString(stem(file), "")
	if at := shiftRE.FindStringIndex(name); at != nil {
		shift = strings.ToUpper(strings.Join(strings.Fields(name[at[0]:at[1]]), ""))
		name = numberRE.ReplaceAllString(strings.TrimSpace(name[:at[0]]), "") + " " + strings.TrimSpace(name[at[1]:])
	}
	for _, p := range dashRE.Split(" "+name+" ", -1) {
		if p = strings.Join(strings.Fields(p), " "); p != "" {
			parts = append(parts, p)
		}
	}
	return parts, shift
}

// order is 1 if the title comes first, -1 if it is the artist, 0 if the name does not tell.
func (n *Namer) order(parts []string, songs []Song) int {
	// What stands in brackets may name others: "Artist - Title (cover by ...)".
	a, b := unbracketed(parts[0]), unbracketed(parts[1])
	score := 0.0
	for _, s := range songs {
		title, artist := unbracketed(s.Title), unbracketed(s.Artist)
		score += alike(a, title) + alike(b, artist) - alike(b, title) - alike(a, artist)
	}
	if score == 0 {
		for _, x := range []struct {
			known bool
			by    float64
		}{{n.titles[plain(a)], 1}, {n.artists[plain(b)], 1}, {n.titles[plain(b)], -1}, {n.artists[plain(a)], -1}} {
			if x.known {
				score += x.by
			}
		}
	}
	switch {
	case score > 0:
		return 1
	case score < 0:
		return -1
	}
	return 0
}

func unbracketed(s string) string {
	if t := strings.TrimSpace(parensRE.ReplaceAllString(s, " ")); t != "" {
		return t
	}
	return s
}

// plain leaves only what counts when names are compared.
func plain(s string) string {
	var list []string
	for w := range wordsOf(s) {
		list = append(list, w)
	}
	slices.Sort(list)
	return strings.Join(list, " ")
}

// alike is the share of the words two names have in common; without spaces "BloodHoundGang" is "Bloodhound Gang".
func alike(a, b string) float64 {
	if x := joined(a); x != "" && x == joined(b) {
		return 1
	}
	wa, wb := wordsOf(a), wordsOf(b)
	common := 0
	for w := range wa {
		if wb[w] {
			common++
		}
	}
	return float64(common) / float64(max(len(wa), len(wb), 1))
}

func joined(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}
