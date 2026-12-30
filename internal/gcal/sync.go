package gcal

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

const (
	interval = 15 * time.Minute // tries again what did not work
	settle   = time.Minute      // without a change, so that several go in one mail to the guests
	longest  = 5 * time.Minute  // but changes wait no longer than this
	keep     = time.Minute      // how long entries that were read are used again
)

const settingKey = "calendar.google"

// ErrCalendar: the account cannot write to this calendar, or it no longer exists.
var ErrCalendar = msg.New("this calendar does not exist or cannot be changed with this Google account")

// settings are stored in the database of the band.
type settings struct {
	Refresh  string `json:"refresh"`  // lasting access to the account
	Calendar string `json:"calendar"` // ID, "" = not chosen yet
	Name     string `json:"name"`
	TimeZone string `json:"timeZone"`
	Language string `json:"language"`
	// Quiet: until the first sync is through, nobody gets a mail about gigs that were confirmed before.
	Quiet bool `json:"quiet"`
}

func (c settings) active() bool { return c.Refresh != "" && c.Calendar != "" }

func (c settings) zone() *time.Location {
	if loc, err := time.LoadLocation(c.TimeZone); err == nil {
		return loc
	}
	return time.UTC
}

// Status is the state of the connection of a band.
type Status struct {
	Connected bool   `json:"connected"` // signed in with Google
	Calendar  string `json:"calendar"`  // ID, "" = not chosen yet
	Name      string `json:"name"`
	SyncAt    int64  `json:"syncAt"` // Unix seconds of the last sync that went through, 0 = none since the start of the server
	// Error: the last sync did not go through.
	Error *msg.Message `json:"error,omitempty"`
}

// Sync keeps the entries of the gigs of one band up to date. gcal_event says which entry belongs to which gig and what
// was written last, so only changes are sent, and what people change in the calendar stays until the gig changes.
type Sync struct {
	client *Client
	store  *editor.Store
	db     *sql.DB
	now    func() time.Time
	kick   chan struct{}
	stop   context.CancelFunc
	ended  chan struct{}

	run sync.Mutex // one sync, or change of the settings, at a time

	mu     sync.Mutex
	status Status
	read   map[string]readEntries // by days
}

type readEntries struct {
	at   time.Time
	list []Entry
}

// NewSync starts the sync of a band; as long as no calendar is chosen it does nothing. Close ends it.
func NewSync(client *Client, store *editor.Store) *Sync {
	s := newSync(client, store)
	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	go s.loop(ctx)
	s.Kick()
	return s
}

func newSync(client *Client, store *editor.Store) *Sync {
	return &Sync{client: client, store: store, db: store.DB(), now: time.Now, kick: make(chan struct{}, 1), ended: make(chan struct{}), read: map[string]readEntries{}}
}

// Close stops the sync and waits for its end.
func (s *Sync) Close() {
	s.stop()
	<-s.ended
}

// Kick says that something may have changed.
func (s *Sync) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Sync) loop(ctx context.Context) {
	defer close(s.ended)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kick:
			for end, quiet := time.After(longest), false; !quiet; {
				select {
				case <-ctx.Done():
					return
				case <-s.kick:
				case <-end:
					quiet = true
				case <-time.After(settle):
					quiet = true
				}
			}
		}
		s.Now(ctx)
	}
}

func (s *Sync) settings(ctx context.Context) (settings, error) {
	var c settings
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, settingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal([]byte(raw), &c)
}

func (s *Sync) save(ctx context.Context, c settings) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = datetime('now')`, settingKey, string(raw))
	s.mu.Lock()
	s.status, s.read = Status{}, map[string]readEntries{}
	s.mu.Unlock()
	return err
}

// Status returns the state of the connection.
func (s *Sync) Status(ctx context.Context) (Status, error) {
	c, err := s.settings(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Connected, st.Calendar, st.Name = c.Refresh != "", c.Calendar, c.Name
	return st, err
}

// SignInURL is the page at Google that allows the access, see Client.SignInURL.
func (s *Sync) SignInURL(state, redirect string) string { return s.client.SignInURL(state, redirect) }

// Connect stores the access that the sign-in with Google gave. A calendar that was chosen before stays chosen.
func (s *Sync) Connect(ctx context.Context, code, redirect string) error {
	refresh, err := s.client.SignIn(ctx, code, redirect)
	if err != nil {
		return err
	}
	s.run.Lock()
	defer s.run.Unlock()
	c, err := s.settings(ctx)
	if err != nil {
		return err
	}
	c.Refresh = refresh
	if err := s.save(ctx, c); err != nil {
		return err
	}
	s.Kick()
	return nil
}

// Disconnect forgets the access. The entries stay in the calendar, and are found again after connecting it anew.
func (s *Sync) Disconnect(ctx context.Context) error {
	s.run.Lock()
	defer s.run.Unlock()
	return s.save(ctx, settings{})
}

// Calendars are the calendars the account can write to.
func (s *Sync) Calendars(ctx context.Context) ([]Calendar, error) {
	c, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	if c.Refresh == "" {
		return nil, ErrSignIn
	}
	return s.client.calendars(ctx, c.Refresh)
}

func (s *Sync) calendar(ctx context.Context, id string) (Calendar, error) {
	list, err := s.Calendars(ctx)
	if err != nil {
		return Calendar{}, err
	}
	for _, c := range list {
		if c.ID == id {
			return c, nil
		}
	}
	return Calendar{}, ErrCalendar
}

// Choose sets the calendar and starts writing the gigs from today on. inviteNow: gigs that are confirmed already send
// their invitations by mail; otherwise the guests are only entered.
func (s *Sync) Choose(ctx context.Context, id, language string, inviteNow bool) error {
	cal, err := s.calendar(ctx, id)
	if err != nil {
		return err
	}
	if _, ok := languages[language]; !ok {
		language = "en"
	}
	s.run.Lock()
	defer s.run.Unlock()
	c, err := s.settings(ctx)
	if err != nil {
		return err
	}
	c.Calendar, c.Name, c.TimeZone, c.Language, c.Quiet = cal.ID, cal.Name, cal.TimeZone, language, !inviteNow
	return s.save(ctx, c)
}

// Now syncs at once and notes how it went.
func (s *Sync) Now(ctx context.Context) {
	s.run.Lock()
	defer s.run.Unlock()
	c, err := s.settings(ctx)
	if err == nil && !c.active() {
		return
	}
	if err == nil {
		err = s.sync(ctx, c)
	}
	if err == nil && c.Quiet {
		c.Quiet = false
		err = s.save(ctx, c)
	}
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Error = nil; err != nil {
		slog.Warn("writing the gigs into the Google calendar failed", "err", err)
		if s.status.Error = msg.From(err); s.status.Error == nil {
			s.status.Error = msg.New("this did not work: {error}", "error", err)
		}
		return
	}
	s.status.SyncAt = s.now().Unix()
}

// row is what is known about an entry in the calendar.
type row struct {
	event    string // ID at Google
	gig      int64
	created  string // of the gig: SQLite gives the ID of a deleted gig to a new one
	part     string
	calendar string
	hash     string // of what was written last, "" = not through yet
	notice   string
	invited  []string
	lastDay  string // of the gig, so that nobody gets a mail when an old one is deleted
}

type rowKey struct {
	gig           int64
	created, part string
}

func (s *Sync) rows(ctx context.Context) (map[rowKey]row, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT event_id, gig_id, gig_created, part, calendar_id, hash, notice, invited, gig_date FROM gcal_event`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[rowKey]row{}
	for rows.Next() {
		var r row
		var invited string
		if err := rows.Scan(&r.event, &r.gig, &r.created, &r.part, &r.calendar, &r.hash, &r.notice, &invited, &r.lastDay); err != nil {
			return nil, err
		}
		r.invited = strings.Fields(invited)
		out[rowKey{r.gig, r.created, r.part}] = r
	}
	return out, rows.Err()
}

func (s *Sync) storeRow(ctx context.Context, r row) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO gcal_event(event_id, gig_id, gig_created, part, calendar_id, hash, notice, invited, gig_date) VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(event_id) DO UPDATE SET hash = excluded.hash, notice = excluded.notice, invited = excluded.invited, gig_date = excluded.gig_date`,
		r.event, r.gig, r.created, r.part, r.calendar, r.hash, r.notice, strings.Join(r.invited, " "), r.lastDay)
	return err
}

func (s *Sync) forget(ctx context.Context, event string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM gcal_event WHERE event_id = ?`, event)
	return err
}

func (s *Sync) persons(ctx context.Context) (map[int64]person, error) {
	list, err := s.store.ListPersons(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]person{}
	for _, p := range list {
		out[p.ID] = person{p.Name, *p.Email}
	}
	return out, nil
}

// created tells when the gigs were created.
func (s *Sync) created(ctx context.Context) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, created_at FROM gig`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// sync brings the calendar up to date. Gigs before today only count if they are in the calendar already.
func (s *Sync) sync(ctx context.Context, c settings) error {
	// Also without anything to write, so that "Bands" shows early when the access is gone.
	if _, err := s.client.accessFor(ctx, c.Refresh); err != nil {
		return err
	}
	gigs, err := s.store.Gigs(ctx)
	if err != nil {
		return err
	}
	persons, err := s.persons(ctx)
	if err != nil {
		return err
	}
	created, err := s.created(ctx)
	if err != nil {
		return err
	}
	known, err := s.rows(ctx)
	if err != nil {
		return err
	}
	today := s.now().In(c.zone()).Format(time.DateOnly)
	words := languages[cmp.Or(c.Language, "en")]
	var failed error
	// Problems with one entry do not hold up the others, those with the access or the limit of Google do.
	note := func(err error) (stop bool) {
		failed = cmp.Or(failed, err)
		return errors.Is(err, ErrSignIn) || errors.Is(err, errLimit) || ctx.Err() != nil
	}
	wanted := map[string]bool{}
	for _, g := range gigs {
		key := rowKey{g.ID, created[g.ID], partGig}
		main, there := known[key]
		if there && main.calendar != c.Calendar {
			main, there = row{}, false
		}
		if g.Date < today && !there {
			continue
		}
		for _, e := range eventsOf(g, persons, main.invited, words) {
			key.part = e.Part
			r, ok := known[key]
			if !ok || r.calendar != c.Calendar {
				r = row{event: newID(), gig: key.gig, created: key.created, part: key.part, calendar: c.Calendar}
			}
			wanted[r.event] = true
			mail := !c.Quiet && max(g.Date, r.lastDay) >= today
			if err := s.write(ctx, c, r, e, g.Date, mail); err != nil && note(err) {
				return failed
			}
		}
	}
	for _, r := range known {
		if wanted[r.event] {
			continue
		}
		mail := len(r.invited) > 0 && r.lastDay >= today && r.calendar == c.Calendar && !c.Quiet
		err := s.client.call(ctx, c.Refresh, http.MethodDelete, eventPath(r.calendar, "/"+r.event), mails(mail), nil, nil)
		if err == nil || errors.Is(err, errNotFound) {
			err = s.forget(ctx, r.event)
		}
		if err != nil && note(err) {
			return failed
		}
	}
	return failed
}

// newID makes an ID for an entry. Known before the entry is created, it cannot get lost, and there are no doubles.
func newID() string {
	raw := make([]byte, 16)
	rand.Read(raw)
	return "slm" + hex.EncodeToString(raw)
}

// write creates or changes an entry if it differs from what was written last.
func (s *Sync) write(ctx context.Context, c settings, r row, e event, date string, mail bool) error {
	want := hash([]any{e, c.TimeZone})
	if r.hash == want {
		return nil
	}
	started := r.hash != "" // it was in the calendar
	body := e.body(c.TimeZone)
	mail = mail && r.notice != e.notice() && len(e.Guests)+len(r.invited) > 0
	if err := s.storeRow(ctx, r); err != nil { // before the entry exists
		return err
	}
	insert := func() error {
		body.ID = r.event
		if len(e.Guests) > 0 {
			body.Attendees = new(merge(nil, nil, e.Guests))
		}
		return s.client.call(ctx, c.Refresh, http.MethodPost, eventPath(c.Calendar, ""), mails(mail), body, nil)
	}
	change := func() error {
		if len(e.Guests)+len(r.invited) > 0 {
			var now item
			if err := s.client.call(ctx, c.Refresh, http.MethodGet, eventPath(c.Calendar, "/"+r.event), nil, nil, &now); err != nil {
				return err
			}
			there := []attendee{}
			if now.Attendees != nil {
				there = *now.Attendees
			}
			body.Attendees = new(merge(there, r.invited, e.Guests))
		}
		body.ID = ""
		return s.client.call(ctx, c.Refresh, http.MethodPatch, eventPath(c.Calendar, "/"+r.event), mails(mail), body, nil)
	}
	var err error
	if started {
		if err = change(); errors.Is(err, errNotFound) { // removed for good
			if err = s.forget(ctx, r.event); err != nil {
				return err
			}
			r.event = newID()
			if err = s.storeRow(ctx, row{event: r.event, gig: r.gig, created: r.created, part: r.part, calendar: r.calendar, invited: r.invited, lastDay: r.lastDay}); err != nil {
				return err
			}
			err = insert()
		}
	} else if err = insert(); errors.Is(err, errExists) { // the answer got lost the last time
		err = change()
	}
	if errors.Is(err, errNotFound) {
		return ErrCalendar
	}
	if err != nil {
		return err
	}
	r.hash, r.notice, r.invited, r.lastDay = want, e.notice(), e.Guests, date
	return s.storeRow(ctx, r)
}

// merge is the new list of guests: those who are there keep their answer, and whoever was added in the calendar stays.
// invited were entered by the app and go if they are no longer wanted.
func merge(there []attendee, invited, wanted []string) []attendee {
	out := []attendee{}
	for _, a := range there {
		if mail := a.email(); slices.Contains(wanted, mail) || !slices.Contains(invited, mail) {
			out = append(out, a)
		}
	}
	for _, mail := range wanted {
		if !slices.ContainsFunc(out, func(a attendee) bool { return a.email() == mail }) {
			out = append(out, attendee{"email": mail})
		}
	}
	return out
}

// Entry is an entry of the calendar for the app.
type Entry struct {
	Title    string `json:"title"`
	Start    string `json:"start"` // "2026-12-31T20:00", all day "2026-12-31"
	End      string `json:"end"`   // all day: the last day, included
	Location string `json:"location"`
	Who      string `json:"who"`   // who entered it, "" = not known
	GigID    int64  `json:"gigId"` // entry of the app, 0 = of somebody else
	Part     string `json:"part"`
	Link     string `json:"link"` // the entry in the Google calendar
}

// Reread makes Entries ask Google again, even if it has just done so.
func (s *Sync) Reread() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.read)
}

// Entries are all entries of the days from and to and those between, in the time zone of the calendar.
func (s *Sync) Entries(ctx context.Context, from, to string) ([]Entry, error) {
	c, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	if !c.active() {
		return []Entry{}, nil
	}
	key := from + " " + to
	s.mu.Lock()
	known, ok := s.read[key]
	s.mu.Unlock()
	if ok && s.now().Sub(known.at) < keep {
		return s.named(ctx, c, known.list)
	}
	list, err := s.entries(ctx, c, from, to)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	for k, r := range s.read {
		if s.now().Sub(r.at) >= keep {
			delete(s.read, k)
		}
	}
	s.read[key] = readEntries{s.now(), list}
	s.mu.Unlock()
	return s.named(ctx, c, list)
}

// entries reads from Google. Who is the mail address and GigID is missing; named fills them in.
func (s *Sync) entries(ctx context.Context, c settings, from, to string) ([]Entry, error) {
	start, err1 := time.ParseInLocation(time.DateOnly, from, c.zone())
	end, err2 := time.ParseInLocation(time.DateOnly, to, c.zone())
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	items, err := s.client.items(ctx, c.Refresh, c.Calendar, c.TimeZone, start, end.AddDate(0, 0, 1))
	if errors.Is(err, errNotFound) {
		return nil, ErrCalendar
	}
	if err != nil {
		return nil, err
	}
	list := []Entry{}
	for _, i := range items {
		e := Entry{Title: i.Summary, Location: i.Location, Link: i.HTMLLink, Part: i.ID}
		if i.Creator != nil {
			e.Who = cmp.Or(i.Creator.DisplayName, i.Creator.Email)
		}
		if i.Start.Date != nil && i.End.Date != nil {
			last, err := time.Parse(time.DateOnly, *i.End.Date)
			if err != nil {
				continue
			}
			e.Start, e.End = *i.Start.Date, max(*i.Start.Date, last.AddDate(0, 0, -1).Format(time.DateOnly))
		} else if i.Start.DateTime != nil && i.End.DateTime != nil {
			e.Start, e.End = localMinute(*i.Start.DateTime, c.zone()), localMinute(*i.End.DateTime, c.zone())
		}
		if e.Start != "" && e.End != "" {
			list = append(list, e)
		}
	}
	return list, nil
}

func localMinute(at string, zone *time.Location) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	return t.In(zone).Format("2006-01-02T15:04")
}

// named adds the gigs, and the names of the people instead of their mail addresses, which not everybody may see.
func (s *Sync) named(ctx context.Context, c settings, list []Entry) ([]Entry, error) {
	rows, err := s.rows(ctx)
	if err != nil {
		return nil, err
	}
	own := map[string]row{}
	for _, r := range rows {
		own[r.event] = r
	}
	persons, err := s.persons(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, p := range persons {
		if p.email != "" {
			names[strings.ToLower(p.email)] = p.name
		}
	}
	out := slices.Clone(list)
	for i := range out {
		e := &out[i]
		r, ok := own[e.Part] // the ID at Google so far
		if e.Part = ""; ok {
			e.GigID, e.Part, e.Who = r.gig, r.part, ""
		} else if strings.Contains(e.Who, "@") {
			e.Who = names[strings.ToLower(e.Who)]
		}
	}
	return out, nil
}

// Preview tells what choosing a calendar would do.
type Preview struct {
	Gigs   int          `json:"gigs"`   // from today on
	Guests int          `json:"guests"` // people who would be invited to gigs that are confirmed already
	Days   []PreviewDay `json:"days"`   // days of gigs on which there are entries already, which may be the same gig
}

type PreviewDay struct {
	Date    string   `json:"date"`
	Gig     string   `json:"gig"`
	Entries []string `json:"entries"`
}

// Preview looks into a calendar before it is chosen. It changes nothing.
func (s *Sync) Preview(ctx context.Context, id string) (Preview, error) {
	p := Preview{Days: []PreviewDay{}}
	cal, err := s.calendar(ctx, id)
	if err != nil {
		return p, err
	}
	c, err := s.settings(ctx)
	if err != nil {
		return p, err
	}
	c.Calendar, c.TimeZone = cal.ID, cal.TimeZone
	gigs, err := s.store.Gigs(ctx)
	if err != nil {
		return p, err
	}
	persons, err := s.persons(ctx)
	if err != nil {
		return p, err
	}
	today := s.now().In(c.zone()).Format(time.DateOnly)
	gigs = slices.DeleteFunc(gigs, func(g editor.GigDetail) bool { return g.Date < today || editor.Cancelled(g.State) })
	if len(gigs) == 0 {
		return p, nil
	}
	list, err := s.entries(ctx, c, gigs[0].Date, gigs[len(gigs)-1].Date)
	if err != nil {
		return p, err
	}
	rows, err := s.rows(ctx)
	if err != nil {
		return p, err
	}
	own := map[string]bool{}
	for _, r := range rows {
		own[r.event] = true
	}
	invited := map[string]bool{}
	for _, g := range gigs {
		p.Gigs++
		for _, mail := range guests(g, persons, nil) {
			invited[mail] = true
		}
		day := PreviewDay{Date: g.Date, Gig: cmp.Or(g.Title, g.Venue), Entries: []string{}}
		for _, e := range list {
			if !own[e.Part] && e.Start[:10] <= g.Date && e.End[:10] >= g.Date {
				day.Entries = append(day.Entries, e.Title)
			}
		}
		if len(day.Entries) > 0 {
			p.Days = append(p.Days, day)
		}
	}
	p.Guests = len(invited)
	return p, nil
}
