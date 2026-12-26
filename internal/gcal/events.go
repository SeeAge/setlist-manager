package gcal

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/editor"
)

// The parts of a gig, each an entry of its own.
const (
	partArrive     = "arrive"
	partSoundcheck = "soundcheck"
	partGig        = "gig"
)

const (
	soundcheckLength = 30 * time.Minute
	defaultLength    = 3 * time.Hour // of a gig without a length
	nightEnds        = "06:00"       // an earlier time that comes after a later one belongs to the next day
)

// texts are the words in the calendar. The server does not know the language of the band; it is the one the
// administrator used when choosing the calendar.
type texts struct {
	arrive, soundcheck, without             string
	states                                  map[string]string
	pa, equipment, effects, backline, mixer string
}

var languages = map[string]texts{
	"en": {
		arrive: "On site", soundcheck: "Soundcheck", without: "without",
		states: map[string]string{"application": "Application", "inquiry": "Inquiry", "confirmed": "Confirmed", "cancelled": "Cancelled"},
		pa:     "PA", equipment: "We bring along", effects: "Effects", backline: "Backline", mixer: "Sound engineer",
	},
	"de": {
		arrive: "Vor-Ort", soundcheck: "Sound-Check", without: "ohne",
		states: map[string]string{"application": "Bewerbung", "inquiry": "Anfrage", "confirmed": "Bestätigt", "cancelled": "Absage"},
		pa:     "PA", equipment: "Wir bringen mit", effects: "Effekte (FX)", backline: "Backline", mixer: "Mischer",
	},
}

// event is an entry as it should be in the calendar.
type event struct {
	Part        string
	Title       string
	Location    string
	Description string
	Free        bool   // does not block the time of the guests
	Start, End  string // "2026-12-31T20:00:00", or all day "2026-12-31" with the day after the last one as the end
	Guests      []string
}

const localTime = "2006-01-02T15:04:05"

func (e event) allDay() bool { return len(e.Start) == len(time.DateOnly) }

// body is the entry for Google, without the guests.
func (e event) body(zone string) item {
	at := func(s string) when {
		if e.allDay() {
			return when{Date: &s}
		}
		return when{DateTime: &s, TimeZone: &zone}
	}
	free := "opaque"
	if e.Free {
		free = "transparent"
	}
	// The status brings an entry back that somebody has deleted in the calendar.
	return item{Status: "confirmed", Summary: e.Title, Description: e.Description, Location: e.Location, Transparency: free, Start: at(e.Start), End: at(e.End)}
}

func hash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// notice changes with everything the guests get a mail about.
func (e event) notice() string { return hash([]any{e.Start, e.End, e.Location, e.Free, e.Guests}) }

// person is what the entries need to know about somebody.
type person struct{ name, email string }

// clock puts a time on the day of the gig, or on the next one if it is in the night after prev.
func clock(date, hhmm string, prev time.Time) time.Time {
	at, _ := time.Parse("2006-01-02 15:04", date+" "+hhmm)
	if !prev.IsZero() && at.Before(prev) && hhmm < nightEnds {
		at = at.AddDate(0, 0, 1)
	}
	return at
}

// eventsOf are the entries of a gig. invited are the guests it has already: only a confirmed gig gets new ones.
func eventsOf(g editor.GigDetail, persons map[int64]person, invited []string, w texts) []event {
	if g.Date == "" {
		return nil
	}
	list := []event{}
	add := func(part, title string, from, to time.Time) {
		list = append(list, event{Part: part, Title: title, Start: from.Format(localTime), End: to.Format(localTime)})
	}
	cancelled := g.State == "cancelled"
	var arrive, soundcheck, start time.Time
	if g.ArriveTime != "" {
		arrive = clock(g.Date, g.ArriveTime, time.Time{})
	}
	if g.SoundcheckTime != "" {
		soundcheck = clock(g.Date, g.SoundcheckTime, arrive)
	}
	if g.StartTime != "" {
		prev := soundcheck
		if prev.IsZero() {
			prev = arrive
		}
		start = clock(g.Date, g.StartTime, prev)
	}
	if !arrive.IsZero() && !cancelled {
		end := soundcheck
		if end.IsZero() {
			end = start
		}
		if !end.After(arrive) { // no soundcheck and no start, or a slip
			end = arrive.Add(soundcheckLength)
		}
		add(partArrive, w.arrive, arrive, end)
	}
	if !soundcheck.IsZero() && !cancelled {
		add(partSoundcheck, w.soundcheck, soundcheck, soundcheck.Add(soundcheckLength))
	}

	e := event{Part: partGig, Title: gigTitle(g, persons, w), Location: location(g), Description: technology(g, w), Free: cancelled}
	if start.IsZero() {
		day, _ := time.Parse(time.DateOnly, g.Date)
		e.Start, e.End = g.Date, day.AddDate(0, 0, 1).Format(time.DateOnly)
	} else {
		length := cmp.Or(time.Duration(g.TargetDurationSec)*time.Second, defaultLength)
		e.Start, e.End = start.Format(localTime), start.Add(length).Format(localTime)
	}
	e.Guests = guests(g, persons, invited)
	return append(list, e)
}

// gigTitle is "<status>: <occasion> - <venue> (without <missing members>)", without what is not known.
func gigTitle(g editor.GigDetail, persons map[int64]person, w texts) string {
	parts := []string{}
	for _, s := range []string{g.Title, g.Venue} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	title := w.states[g.State]
	if len(parts) > 0 {
		title += ": " + strings.Join(parts, " - ")
	}
	missing := []string{}
	for _, a := range g.Lineup {
		if a.State == editor.AttendanceAbsent || a.State == editor.AttendanceSought {
			missing = append(missing, persons[a.PersonID].name)
		}
	}
	if len(missing) > 0 {
		title += " (" + w.without + " " + strings.Join(missing, ", ") + ")"
	}
	return title
}

// location is the address, or the venue if there is none.
func location(g editor.GigDetail) string { return cmp.Or(g.Address, g.Venue) }

// technology is the description. Fee, admission and notes stay in the app: not everybody may see them.
func technology(g editor.GigDetail, w texts) string {
	lines := []string{}
	for _, f := range [][2]string{{w.pa, g.PA}, {w.equipment, g.Equipment}, {w.effects, g.FX}, {w.backline, g.Backline}, {w.mixer, g.Mixer}} {
		if f[1] != "" {
			lines = append(lines, f[0]+": "+f[1])
		}
	}
	return strings.Join(lines, "\n")
}

// guests are the mail addresses of everybody who takes part, in lower case.
func guests(g editor.GigDetail, persons map[int64]person, invited []string) []string {
	list := []string{}
	add := func(id int64) {
		mail := strings.ToLower(persons[id].email)
		if mail != "" && !slices.Contains(list, mail) && (g.State == "confirmed" || slices.Contains(invited, mail)) {
			list = append(list, mail)
		}
	}
	for _, a := range g.Lineup {
		if a.State == editor.AttendancePresent {
			add(a.PersonID)
		}
	}
	for _, s := range g.Substitutes {
		add(s.PersonID)
	}
	slices.Sort(list)
	return list
}
