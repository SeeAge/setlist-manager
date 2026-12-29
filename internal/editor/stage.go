package editor

import (
	"fmt"
	"math"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/SeeAge/setlist-manager/internal/setlist"
)

// ChooseCast picks the singer variant of an arrangement, like column C of the "Auswahl" sheet:
// a cast fixed in the setlist wins; otherwise the cast with the lowest priority whose singers
// are all present. "Alle", "?" and casts without singers always fit. nil = no singer present.
// The same rule is implemented in ui/js/editor-core.js (chooseCast) for the live view.
func ChooseCast(a *Arrangement, fixed *int64, present map[int64]bool) *Cast {
	if fixed != nil {
		for i := range a.Casts {
			if a.Casts[i].ID == *fixed {
				return &a.Casts[i]
			}
		}
	}
	for i := range a.Casts {
		c := &a.Casts[i]
		if c.Mode != "persons" {
			return c
		}
		ok := len(c.Singers) > 0
		for _, p := range c.Singers {
			ok = ok && present[p]
		}
		if ok {
			return c
		}
	}
	return nil
}

// CastLabel is the singer text as in the sheet: "Mia&Ben", "Alle", "?".
func CastLabel(c *Cast, names map[int64]string) string {
	if c == nil {
		return "kein Sänger"
	}
	switch c.Mode {
	case "all":
		return "Alle"
	case "unknown":
		return "?"
	case "none":
		return ""
	}
	parts := make([]string, 0, len(c.Singers))
	for _, p := range c.Singers {
		parts = append(parts, names[p])
	}
	return strings.Join(parts, "&")
}

func (sl *Setlist) presentSet() map[int64]bool {
	present := make(map[int64]bool, len(sl.Present))
	for _, p := range sl.Present {
		present[p] = true
	}
	return present
}

// PlayedRecording returns the file Practice plays for an entry with arrangement a, 0 = the default one.
func (sl *Setlist) PlayedRecording(a *Arrangement, e Entry) int64 {
	if r, _ := a.RecordingFor(ChooseCast(a, e.CastID, sl.presentSet())); r != nil {
		return r.MediaID
	}
	return 0
}

func mediaURL(id int64, version string) string {
	return fmt.Sprintf("/api/media/%d?v=%s", id, url.QueryEscape(version))
}

// StageSetlist converts an edited setlist into the format of the stage view (the former CSV):
// one header row per section, durations including the padding, reserve marked with "x",
// a break row after a section with a break.
// "Heute nicht" is left out.
func StageSetlist(sl *Setlist, rep *Repertoire) []setlist.Entry {
	arr := make(map[int64]*Arrangement, len(rep.Arrangements))
	for i := range rep.Arrangements {
		arr[rep.Arrangements[i].ID] = &rep.Arrangements[i]
	}
	names := map[int64]string{}
	for _, p := range rep.Persons {
		names[p.ID] = p.Name
	}
	present := sl.presentSet()
	factor := 1 + sl.PaddingPct/100

	// A break only counts between played sections: the one after the last set or encore is left out.
	lastTimed := -1
	for i, sec := range sl.Sections {
		if sec.Kind == "set" || sec.Kind == "encore" {
			lastTimed = i
		}
	}

	entries := []setlist.Entry{}
	nr := 0
	for si, sec := range sl.Sections {
		if sec.Kind == "excluded" {
			continue
		}
		entries = append(entries, setlist.Entry{SongName: sec.Name, IsHeader: true})
		played := sec.Kind == "set" || sec.Kind == "encore"
		var prev *guitarState
		manual := false
		for _, e := range sec.Entries {
			a := arr[e.ArrangementID]
			if a == nil {
				continue
			}
			c := ChooseCast(a, e.CastID, present)
			// Automatic guitar change before the song, as in the editor (editor-core.js analyze).
			if played && !e.IsReserve {
				if a.Kind != "song" && a.Kind != "medley" {
					manual = manual || changeFillerRE.MatchString(a.Title)
				} else {
					cur := guitarState{acoustic: strings.Contains(strings.ToLower(a.Solos), "akustik")}
					if c != nil {
						cur.guitar = c.Guitar
					}
					if prev != nil && !manual {
						if kind := guitarChangeKind(*prev, cur); kind != "" && !e.SkipChange {
							entries = append(entries, setlist.Entry{
								SongName:    GuitarChangeTitle[kind],
								Duration:    formatDuration(int(math.Round(GuitarChangeSec * factor))),
								DurationSec: GuitarChangeSec,
							})
						}
					}
					prev, manual = &cur, false
				}
			}
			x := setlist.Entry{
				SongName:       a.Title,
				SongID:         a.ID,
				Singer:         CastLabel(c, names),
				Duration:       formatDuration(int(math.Round(float64(a.DurationSec) * factor))),
				LyricsFileName: a.LyricsFor(c),
				Artist:         a.Artist,
				BPM:            a.BPM,
				IsMedley:       a.Kind == "medley",
				DurationSec:    a.DurationSec,
				StartBy:        a.StartBy,
				Solos:          a.Solos,
				Genre:          a.Genre,
				Year:           a.Year,
				Comment:        a.Comment,
			}
			// Counted like the column "#" of the print versions.
			if played && (a.Kind == "song" || a.Kind == "medley") {
				nr++
				x.Nr = nr
			}
			if a.AudioID > 0 {
				x.Audio = &setlist.Audio{URL: mediaURL(a.AudioID, a.AudioVer), Size: a.AudioSize}
			}
			r, missing := a.RecordingFor(c)
			if r != nil {
				x.Audio = &setlist.Audio{URL: mediaURL(r.MediaID, r.Version), Size: r.Size}
			}
			x.PitchMissing = missing
			for _, r := range a.Recordings {
				if r.Linked {
					x.Recordings = append(x.Recordings, setlist.Audio{URL: mediaURL(r.MediaID, r.Version), Size: r.Size,
						Kind: r.Kind, Label: r.Label, Name: strings.TrimSuffix(path.Base(r.Path), path.Ext(r.Path))})
				}
			}
			if c != nil {
				// "Tune" of the stage view = pitch (e.g. "-1HT"), "Guitar" = guitar tuning (E, Es, DDs),
				// as in the guitar colors of the settings.
				x.Duet = c.Duet && c.Mode == "persons" && len(c.Singers) > 1
				x.Tune = c.Pitch
				x.Guitar = c.Guitar
				x.Key = c.Key
				x.Bass = c.Bass
				x.StartNote = c.StartNote
			}
			if s := pickSheet(a.Sheets, x.Key); s != nil {
				x.SheetID, x.SheetKey, x.SheetWhite, x.Transpose = s.ID, s.Key, s.White, s.Transpose
			}
			if e.IsReserve || sec.Kind == "reserve" {
				x.Reserve = "x"
			}
			entries = append(entries, x)
		}
		// Break after the set: its own row, so the stage counts it in the ETA and shows a break card.
		if sec.BreakAfterSec > 0 && si < lastTimed && (sec.Kind == "set" || sec.Kind == "encore") {
			entries = append(entries, setlist.Entry{
				SongName: fmt.Sprintf("Pause (%d min)", (sec.BreakAfterSec+30)/60),
				Duration: formatDuration(sec.BreakAfterSec),
				IsBreak:  true,
			})
		}
	}
	return entries
}

// Automatic guitar changes: 60 s each, "!Akustikgitarre" when the acoustic
// guitar comes in, otherwise "!Gitarrenwechsel" when the Git column differs (also after an acoustic song).
// Same rules as guitarChangeKind in ui/js/editor-core.js.
const GuitarChangeSec = 60

var GuitarChangeTitle = map[string]string{"change": "!Gitarrenwechsel", "acoustic": "!Akustikgitarre"}

var changeFillerRE = regexp.MustCompile(`(?i)gitarrenwechsel|akustikgitarre`)

type guitarState struct {
	guitar   string
	acoustic bool
}

func guitarChangeKind(prev, cur guitarState) string {
	if cur.acoustic && !prev.acoustic {
		return "acoustic"
	}
	p, c := strings.ToLower(strings.TrimSpace(prev.guitar)), strings.ToLower(strings.TrimSpace(cur.guitar))
	if p != "" && c != "" && p != c {
		return "change"
	}
	return ""
}

func formatDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}
