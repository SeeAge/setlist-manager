// Package setlist holds the setlist model, the CSV import and the file based store.
package setlist

import (
	"strings"
	"time"
)

// Entry is one row of a setlist, as exported by the setlist spreadsheet
// (CSV columns SongName, Singer, Tune, Guitar, Duration, Reserve, LyricsFileName).
type Entry struct {
	SongName string `json:"songName"`
	Singer   string `json:"singer"`
	// Duet marks a song whose singers sing it as a duet (from the editor), not lead voice and backing vocals.
	Duet   bool   `json:"duet,omitempty"`
	Tune   string `json:"tune"`
	Guitar string `json:"guitar"`
	// Duration as exported by Google Sheets: fraction of a day ("0.0025" / "0,0025") or "m:ss" / "h:mm:ss".
	Duration string `json:"duration"`
	// Reserve "x" marks a reserve song that is not counted in the remaining time.
	Reserve string `json:"reserve"`
	// LyricsFileName is the lyrics file name without ".docx"; empty for rows without lyrics.
	LyricsFileName string `json:"lyricsFileName"`
	// SheetID is the sheet of the keyboarder (from the editor), 0 = none.
	SheetID int64 `json:"sheetId,omitempty"`
	// SheetWhite shows this sheet on a white background.
	SheetWhite bool `json:"sheetWhite,omitempty"`
	// SheetKey is the key the sheet is written in, Key the one the song is played in with this singer.
	SheetKey string `json:"sheetKey,omitempty"`
	Key      string `json:"key,omitempty"`
	// Transpose is the number of semitones the keyboarder sets for this sheet; nil = unknown (or no sheet).
	Transpose *int `json:"transpose,omitempty"`
	// SongID is the version in the repertoire (arrangement.id, from the editor), 0 = unknown.
	SongID int64 `json:"songId,omitempty"`
	// IsHeader marks section rows such as "Set 1" (in the CSV: LyricsFileName == "Lyrics Link").
	IsHeader bool `json:"isHeader,omitempty"`
	// BPM is the tempo from the repertoire (from the editor; for the metronome), 0 = unknown.
	BPM float64 `json:"bpm,omitempty"`
	// IsMedley marks medleys (from the editor): they have no single tempo, so a missing BPM is fine.
	IsMedley bool `json:"isMedley,omitempty"`
	// Artist of the song (from the editor; for the player's lock screen).
	Artist string `json:"artist,omitempty"`
	// Audio is the MP3 to play (from the editor), nil = none: the recording at the pitch of the singers, else the default one.
	Audio *Audio `json:"audio,omitempty"`
	// PitchMissing: Audio is at another pitch than Tune, because the song has no recording at that one.
	PitchMissing bool `json:"pitchMissing,omitempty"`
	// Recordings are all recordings of the song that can be played (from the editor), Audio among them.
	Recordings []Audio `json:"recordings,omitempty"`
	// Further columns the band can show in the live views (from the editor, see ui/js/stage-columns.js).
	Nr          int    `json:"nr,omitempty"`          // number in the setlist, 0 = not counted (fillers, section Reserve)
	DurationSec int    `json:"durationSec,omitempty"` // without the padding that Duration includes
	Bass        string `json:"bass,omitempty"`
	StartNote   string `json:"startNote,omitempty"`
	StartBy     string `json:"startBy,omitempty"`
	Solos       string `json:"solos,omitempty"`
	Genre       string `json:"genre,omitempty"`
	Year        int    `json:"year,omitempty"`
	Comment     string `json:"comment,omitempty"`
	// IsBreak marks a break after a set (from the editor); Duration is the break length.
	IsBreak bool `json:"isBreak,omitempty"`
}

// Audio is a playable file of a setlist row.
type Audio struct {
	// URL with the file version, so a changed file gets a new URL (and a new offline copy).
	URL  string `json:"url"`
	Size int64  `json:"size"`
	// Only in Entry.Recordings: kind (package recording), label and file name without extension.
	Kind  string `json:"kind,omitempty"`
	Label string `json:"label,omitempty"`
	Name  string `json:"name,omitempty"`
}

// HasLyrics reports whether the row is a song with a lyrics file.
func (e Entry) HasLyrics() bool { return !e.IsHeader && e.LyricsFileName != "" }

// Setlist is one uploaded setlist.
type Setlist struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Uploaded time.Time `json:"uploaded"`
	// Date of the gig (YYYY-MM-DD, setlists from the editor), empty = unknown.
	Date    string  `json:"date,omitempty"`
	Entries []Entry `json:"entries"`
	// MissingLyrics lists lyrics referenced by the setlist that the server could not find.
	MissingLyrics []string `json:"missingLyrics"`
}

// Summary is the list view of a setlist.
type Summary struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Uploaded  time.Time `json:"uploaded"`
	Date      string    `json:"date,omitempty"` // as in Setlist
	SongCount int       `json:"songCount"`
	// SheetCount is the number of songs with a sheet for the keyboarder (setlists from the editor).
	SheetCount int `json:"sheetCount"`
	// Gaps names the songs without lyrics, sheet or tempo (setlists from the editor), nil = not checked.
	Gaps *Gaps `json:"gaps,omitempty"`
}

// Gaps lists the songs of a setlist (each once, reserve included, no fillers) that lack data on stage.
// The same rule is implemented in ui/js/core.js (songGaps) for the copies on the device.
type Gaps struct {
	Songs  int      `json:"songs"` // number of songs checked
	Lyrics []string `json:"lyrics"`
	Sheets []string `json:"sheets"`
	BPM    []string `json:"bpm"`
}

// Summary returns the list view of s.
func (s Setlist) Summary() Summary {
	n := 0
	for _, e := range s.Entries {
		if e.HasLyrics() {
			n++
		}
	}
	return Summary{ID: s.ID, Name: s.Name, Uploaded: s.Uploaded, SongCount: n}
}

// LyricsFiles returns the distinct lyrics file names of the setlist in order.
func (s Setlist) LyricsFiles() []string {
	seen := map[string]bool{}
	var files []string
	for _, e := range s.Entries {
		if e.HasLyrics() && !seen[e.LyricsFileName] {
			seen[e.LyricsFileName] = true
			files = append(files, e.LyricsFileName)
		}
	}
	return files
}

// ValidFileName reports whether name is a plain file name without path parts.
func ValidFileName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, `/\`) && !strings.ContainsRune(name, 0)
}
