package setlist

import (
	"bytes"
	"encoding/csv"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

const headerMarker = "Lyrics Link"

// ParseCSV reads the CSV that the setlist spreadsheet exports for the visualizer.
// It accepts ";", "," or tab as delimiter, UTF-8 or Latin-1 (the MAUI app read Latin-1),
// and matches the column names case-insensitively.
func ParseCSV(data []byte) ([]Entry, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	text := string(data)
	if !utf8.Valid(data) {
		text = latin1ToUTF8(data)
	}

	r := csv.NewReader(strings.NewReader(text))
	r.Comma = detectDelimiter(text)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true

	header, err := r.Read()
	if err != nil {
		return nil, msg.New("the CSV has no header row: {error}", "error", err)
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if _, ok := col["songname"]; !ok {
		return nil, msg.New("the CSV has no column SongName")
	}

	var entries []Entry
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, msg.New("the CSV could not be read: {error}", "error", err)
		}
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		e := Entry{
			SongName:       get("songname"),
			Singer:         get("singer"),
			Tune:           get("tune"),
			Guitar:         get("guitar"),
			Duration:       get("duration"),
			Reserve:        get("reserve"),
			LyricsFileName: get("lyricsfilename"),
		}
		if e.LyricsFileName == headerMarker {
			entries = append(entries, Entry{SongName: e.SongName, IsHeader: true})
			continue
		}
		if e.SongName == "" && e.LyricsFileName == "" {
			continue
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func detectDelimiter(text string) rune {
	first, _, _ := strings.Cut(text, "\n")
	best, bestCount := ',', -1
	for _, d := range []rune{';', ',', '\t'} {
		if n := strings.Count(first, string(d)); n > bestCount {
			best, bestCount = d, n
		}
	}
	return best
}

func latin1ToUTF8(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}
