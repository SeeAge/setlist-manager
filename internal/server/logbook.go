package server

import (
	"cmp"
	"context"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/distance"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/gcal"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// The mileage log of a user: the trips of a year to the gigs and rehearsals of all their bands, for the tax return.
// Gigs come from the app, rehearsals from the Google calendar of the band.

// Why a trip does not count by itself.
const (
	reasonCancelled   = "cancelled"
	reasonUnconfirmed = "unconfirmed" // application or inquiry
	reasonAbsent      = "absent"
	reasonOpen        = "open"       // not known yet whether the user is there
	reasonSubstitute  = "substitute" // rehearsals of a band the user only helps out in
)

// Why the kilometers of a trip are missing, besides the states of distance.
const (
	kmPending     = "pending"
	kmFailed      = "failed"
	kmOff         = "off" // the server looks up no distances
	kmNoHome      = "no-home"
	kmNoRoom      = "no-room"
	kmNoAddress   = "no-address" // of the gig
	kmUnknownHome = "unknown-home"
	kmUnknownRoom = "unknown-room"
	kmUnknownGig  = "unknown-address"
	kmNoRoad      = "no-road"
)

type logTrip struct {
	Band   string `json:"band"`
	Kind   string `json:"kind"`  // "gig" or "rehearsal"
	GigID  int64  `json:"gigId"` // 0 = rehearsal
	Date   string `json:"date"`
	Title  string `json:"title"`
	Venue  string `json:"venue"`
	Reason string `json:"reason"` // why it does not count by itself, "" = it does
	Counts bool   `json:"counts"`
	Via    string `json:"via"`
	// KM is what counts, there and back; Manual says that the user has entered it. Calculated is what the map says, if known.
	KM         *float64 `json:"km"`
	Manual     bool     `json:"manual"`
	Calculated *float64 `json:"calculated"`
	Problem    string   `json:"problem"` // why there is nothing calculated
	Found      string   `json:"found"`   // where the map has the address
	Rough      bool     `json:"rough"`   // only the town was found
}

type logPerson struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type logBand struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	PersonID int64       `json:"personId"` // who the user is, 0 = nobody in this band
	Persons  []logPerson `json:"persons"`
	Room     string      `json:"room"`     // address of the rehearsal room
	Calendar bool        `json:"calendar"` // there is one, and so there are rehearsals
	// Error: the calendar could not be read, so rehearsals are missing.
	Error *msg.Message `json:"error,omitempty"`
}

type logbook struct {
	Year  int       `json:"year"`
	Years []int     `json:"years"` // that have gigs, and this one
	Home  string    `json:"home"`
	Bands []logBand `json:"bands"`
	Trips []logTrip `json:"trips"`
}

func registerLogbook(mux *http.ServeMux, store *accounts.Store, reg *registry, finder *distance.Finder) {
	own := func(next func(w http.ResponseWriter, r *http.Request, user int64)) http.HandlerFunc {
		return signedIn(func(w http.ResponseWriter, r *http.Request) {
			id := identityOf(r)
			switch {
			case id.id == 0:
				httpError(w, http.StatusBadRequest, msg.New("sign-in is switched off on this server"))
			case id.Can(RoleSubstitute) && !id.Can(RoleAdmin):
				httpError(w, http.StatusForbidden, msg.New("substitutes have no access to this"))
			default:
				next(w, r, id.id)
			}
		})
	}
	// band passes on a band the user may open.
	band := func(w http.ResponseWriter, r *http.Request, id string, next func(store *editor.Store)) {
		b, done, ok := reg.use(id)
		if ok {
			defer done()
		}
		if !ok || !identityOf(r).CanOpen(id) || b.Editor == nil {
			httpError(w, http.StatusNotFound, ErrNoBand)
			return
		}
		next(b.Editor)
	}

	mux.HandleFunc("GET /api/session/home", own(func(w http.ResponseWriter, r *http.Request, user int64) {
		address, err := store.Home(r.Context(), user)
		if err != nil {
			accountError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"address": address})
	}))
	mux.HandleFunc("PUT /api/session/home", own(func(w http.ResponseWriter, r *http.Request, user int64) {
		var in struct{ Address string }
		if !readJSON(w, r, &in) {
			return
		}
		before, err := store.Home(r.Context(), user)
		if err == nil {
			err = store.SetHome(r.Context(), user, in.Address)
		}
		if err != nil {
			accountError(w, err)
			return
		}
		forgetHome(r.Context(), finder, before)
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("GET /api/logbook", own(func(w http.ResponseWriter, r *http.Request, user int64) {
		year := time.Now().Year()
		if q := r.URL.Query().Get("year"); q != "" {
			var err error
			if year, err = strconv.Atoi(q); err != nil || year < 1970 || year > 2200 {
				httpError(w, http.StatusBadRequest, msg.New("invalid year"))
				return
			}
		}
		log, err := loadLogbook(r.Context(), store, reg, finder, identityOf(r), year)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, log)
	}))
	mux.HandleFunc("PUT /api/logbook/trips", own(func(w http.ResponseWriter, r *http.Request, user int64) {
		var in struct {
			Band string `json:"band"`
			editor.Trip
		}
		if !readJSON(w, r, &in) {
			return
		}
		band(w, r, in.Band, func(store *editor.Store) {
			if err := store.SetTrip(r.Context(), user, in.Trip); err != nil {
				editorError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}))
	mux.HandleFunc("PUT /api/logbook/bands/{id}", own(func(w http.ResponseWriter, r *http.Request, user int64) {
		var in struct {
			PersonID int64 `json:"personId"` // 0 = not in this band
		}
		if !readJSON(w, r, &in) {
			return
		}
		band(w, r, r.PathValue("id"), func(store *editor.Store) {
			if err := store.SetUserPerson(r.Context(), user, in.PersonID); err != nil {
				editorError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}))
}

// forgetHome removes a former address from the cache of the distances.
func forgetHome(ctx context.Context, finder *distance.Finder, address string) {
	if finder == nil || address == "" {
		return
	}
	if err := finder.Forget(context.WithoutCancel(ctx), distance.Address{Text: address}); err != nil {
		slog.Warn("distances of a former address not removed", "err", err)
	}
}

func loadLogbook(ctx context.Context, store *accounts.Store, reg *registry, finder *distance.Finder, id Identity, year int) (*logbook, error) {
	home, err := store.Home(ctx, id.id)
	if err != nil {
		return nil, err
	}
	log := &logbook{Year: year, Years: []int{year, time.Now().Year()}, Home: home, Bands: []logBand{}, Trips: []logTrip{}}
	for _, info := range reg.infos() {
		if !id.CanOpen(info.ID) {
			continue
		}
		b, done, ok := reg.use(info.ID)
		if !ok {
			continue
		}
		if b.Editor != nil {
			err = log.addBand(ctx, b.Band, info.Name, finder, id)
		}
		done()
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(log.Years)
	log.Years = slices.Compact(log.Years)
	slices.SortStableFunc(log.Trips, func(a, b logTrip) int { return cmp.Compare(a.Date, b.Date) })
	return log, nil
}

// addBand adds a band with its trips, none if the user is nobody in it.
func (l *logbook) addBand(ctx context.Context, b Band, name string, finder *distance.Finder, id Identity) error {
	persons, err := b.Editor.GigPersons(ctx)
	if err != nil {
		return err
	}
	person, chosen, err := b.Editor.UserPerson(ctx, id.id)
	if err != nil {
		return err
	}
	if !chosen {
		person = guessPerson(persons, id)
	}
	room, err := b.Editor.Rehearsal(ctx)
	if err != nil {
		return err
	}
	lb := logBand{ID: b.ID, Name: name, PersonID: person, Persons: []logPerson{}, Room: room.Address}
	member := false
	for _, p := range persons {
		if p.Active || p.ID == person {
			lb.Persons = append(lb.Persons, logPerson{p.ID, p.Name})
		}
		member = member || p.ID == person && p.IsMember
	}
	if person == 0 {
		l.Bands = append(l.Bands, lb)
		return nil
	}
	changes, err := b.Editor.Trips(ctx, id.id)
	if err != nil {
		return err
	}
	finish := func(t logTrip, to distance.Address) error {
		if err := t.finish(ctx, finder, changes, l.Home, room.Address, to); err != nil {
			return err
		}
		l.Trips = append(l.Trips, t)
		return nil
	}

	gigs, err := b.Editor.Gigs(ctx)
	if err != nil {
		return err
	}
	prefix := strconv.Itoa(l.Year) + "-"
	for _, g := range gigs {
		if g.Date == "" {
			continue
		}
		if y, err := strconv.Atoi(g.Date[:4]); err == nil {
			l.Years = append(l.Years, y)
		}
		if !strings.HasPrefix(g.Date, prefix) {
			continue
		}
		t := logTrip{Band: b.ID, Kind: "gig", GigID: g.ID, Date: g.Date, Title: g.Title, Venue: g.Venue, Reason: gigReason(g, person)}
		if err := finish(t, distance.Address{Text: g.Address, Town: g.Venue}); err != nil {
			return err
		}
	}

	rehearsals, err := l.rehearsals(ctx, b, &lb, room.Words, prefix)
	if err != nil {
		return err
	}
	for _, t := range rehearsals {
		if !member && t.Reason == "" {
			t.Reason = reasonSubstitute
		}
		if err := finish(t, distance.Address{Text: room.Address}); err != nil {
			return err
		}
	}
	l.Bands = append(l.Bands, lb)
	return nil
}

// guessPerson finds the member of the band that has the name of the user, 0 = none.
func guessPerson(persons []editor.GigPerson, id Identity) int64 {
	first, _, _ := strings.Cut(id.Name, " ")
	for _, name := range []string{id.Name, id.User, first} {
		for _, p := range persons {
			if p.IsMember && p.Active && strings.EqualFold(p.Name, name) {
				return p.ID
			}
		}
	}
	return 0
}

// gigReason tells why a person does not drive to a gig, "" = they do.
func gigReason(g editor.GigDetail, person int64) string {
	if g.State == "cancelled" {
		return reasonCancelled
	}
	reason := reasonAbsent
	if g.HasSubstitute(person) {
		reason = ""
	}
	for _, a := range g.Lineup {
		if a.PersonID != person {
			continue
		}
		switch a.State {
		case editor.AttendancePresent:
			reason = ""
		case editor.AttendanceOpen:
			reason = reasonOpen
		}
	}
	if reason == "" && g.State != "confirmed" {
		return reasonUnconfirmed
	}
	return reason
}

// rehearsals reads the rehearsals of the year from the calendar, one for each day. If the calendar cannot be read, the
// band gets the error and the log has no rehearsals.
func (l *logbook) rehearsals(ctx context.Context, b Band, lb *logBand, words, prefix string) ([]logTrip, error) {
	if b.Calendar == nil {
		return nil, nil
	}
	st, err := b.Calendar.Status(ctx)
	if err != nil {
		return nil, err
	}
	if lb.Calendar = st.Connected && st.Calendar != ""; !lb.Calendar {
		return nil, nil
	}
	entries, err := b.Calendar.Entries(ctx, prefix+"01-01", prefix+"12-31")
	if err != nil {
		if lb.Error = msg.From(err); lb.Error == nil {
			lb.Error = msg.New("this did not work: {error}", "error", err)
		}
		return nil, nil
	}
	list, at := []logTrip{}, map[string]int{}
	for _, e := range entries {
		is, off := rehearsal(e, words)
		date := e.Start[:len(time.DateOnly)]
		// Bands that share a calendar see the same rehearsal.
		if !is || !strings.HasPrefix(date, prefix) || slices.ContainsFunc(l.Trips, func(t logTrip) bool {
			return t.Kind == "rehearsal" && t.Date == date && t.Title == e.Title && t.Band != b.ID
		}) {
			continue
		}
		t := logTrip{Band: b.ID, Kind: "rehearsal", Date: date, Title: e.Title}
		if off {
			t.Reason = reasonCancelled
		}
		if i, ok := at[date]; !ok {
			at[date] = len(list)
			list = append(list, t)
		} else if off {
			list[i] = t
		}
	}
	return list, nil
}

const usualWords = "probe, rehearsal"

// calledOff are words that say that there is no rehearsal. "without" and "not" are none: "Rehearsal without Mia" is one.
var calledOff = []string{"keine ", "fällt aus", "faellt aus", "entfällt", "entfaellt", "abgesagt", "no rehearsal", "cancelled", "canceled", "called off"}

// rehearsal reports whether an entry of the calendar is a rehearsal, and whether it says that it does not take place.
func rehearsal(e gcal.Entry, words string) (is, off bool) {
	if e.GigID != 0 {
		return false, false
	}
	title := strings.ToLower(e.Title)
	text := title
	if strings.TrimSpace(words) == "" {
		words = usualWords
		text = strings.ReplaceAll(title, "proberaum", "") // "tidy up the rehearsal room"
	}
	for word := range strings.SplitSeq(strings.ToLower(words), ",") {
		if word = strings.TrimSpace(word); word != "" && strings.Contains(text, word) {
			is = true
		}
	}
	return is, slices.ContainsFunc(calledOff, func(s string) bool { return strings.Contains(title, s) })
}

// finish adds what the user has changed, and the kilometers.
func (t *logTrip) finish(ctx context.Context, finder *distance.Finder, changes []editor.Trip, home, room string, to distance.Address) error {
	t.Counts = t.Reason == ""
	for _, c := range changes {
		if c.GigID != t.GigID || t.GigID == 0 && c.Date != t.Date {
			continue
		}
		if c.Counts != nil {
			t.Counts = *c.Counts
		}
		t.Via, t.KM, t.Manual = c.Via, c.KM, c.KM != nil
	}
	if !t.Counts { // no need to tell anybody the address
		return nil
	}
	meters, problem, err := t.meters(ctx, finder, home, room, to)
	if err != nil {
		return err
	}
	if t.Problem = problem; problem == "" {
		t.Calculated = new(math.Round(float64(meters)/100) / 10)
		if !t.Manual {
			t.KM = t.Calculated
		}
	}
	return nil
}

// meters is the way there and back.
func (t *logTrip) meters(ctx context.Context, finder *distance.Finder, home, room string, to distance.Address) (int, string, error) {
	viaRoom := t.Kind == "gig" && t.Via != editor.ViaNot
	switch {
	case finder == nil:
		return 0, kmOff, nil
	case home == "":
		return 0, kmNoHome, nil
	case (viaRoom || t.Kind == "rehearsal") && room == "":
		return 0, kmNoRoom, nil
	case to.Empty():
		return 0, kmNoAddress, nil
	}
	type leg struct {
		from, to                 distance.Address
		times                    int
		unknownFrom, unknownGoal string
	}
	atHome, atRoom := distance.Address{Text: home}, distance.Address{Text: room}
	goal := kmUnknownGig
	if t.Kind == "rehearsal" {
		goal = kmUnknownRoom
	}
	legs := []leg{{atHome, to, 2, kmUnknownHome, goal}}
	if viaRoom {
		legs = []leg{{atHome, atRoom, 1, kmUnknownHome, kmUnknownRoom}, {atRoom, to, 1, kmUnknownRoom, goal}, {atHome, to, 1, kmUnknownHome, goal}}
		if t.Via == editor.ViaBoth {
			legs = []leg{{atHome, atRoom, 2, kmUnknownHome, kmUnknownRoom}, {atRoom, to, 2, kmUnknownRoom, goal}}
		}
	}
	sum, problem := 0, ""
	for _, l := range legs {
		found, err := finder.Leg(ctx, l.from, l.to)
		if err != nil {
			return 0, "", err
		}
		if l.to == to {
			t.Found, t.Rough = found.To.Name, found.To.Rough
		}
		sum += l.times * found.Meters
		if found.State != distance.Found && (problem == "" || problem == kmPending) {
			problem = map[distance.State]string{distance.Pending: kmPending, distance.Failed: kmFailed, distance.NoRoad: kmNoRoad,
				distance.UnknownFrom: l.unknownFrom, distance.UnknownTo: l.unknownGoal}[found.State]
		}
	}
	return sum, problem, nil
}

// deleteLogbookOf removes the mileage log of a deleted user from all bands.
func deleteLogbookOf(ctx context.Context, reg *registry, user int64) {
	for _, info := range reg.infos() {
		b, done, ok := reg.use(info.ID)
		if !ok {
			continue
		}
		if b.Editor != nil {
			if err := b.Editor.DeleteLogbookOf(ctx, user); err != nil {
				slog.Warn("mileage log of a deleted user not removed", "band", info.ID, "err", err)
			}
		}
		done()
	}
}
