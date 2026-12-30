// Package distance finds out how far it is by car from one address to another, with the public services of
// OpenStreetMap. They cost nothing and need no account, but allow at most one request per second. So everything is
// looked up once, in the background, and kept in the database.
package distance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pause      = 1100 * time.Millisecond // between two requests
	retryError = 5 * time.Minute         // after a service did not answer
	retryPlace = 7 * 24 * time.Hour      // after an address was not found: the map may know it by then
	around     = 1.5                     // degrees around the start in which places are preferred
	userAgent  = "Setlist-Manager (+https://github.com/SeeAge/setlist-manager)"
)

const schema = `
-- Addresses and distances that were looked up, see internal/distance. Only a cache.
CREATE TABLE IF NOT EXISTS place (
    query           TEXT    PRIMARY KEY,                -- address and town as entered
    lat             REAL,                               -- NULL = not found
    lon             REAL,
    country         TEXT    NOT NULL DEFAULT '',
    name            TEXT    NOT NULL DEFAULT '',        -- as in the map
    rough           INTEGER NOT NULL DEFAULT 0,
    found_at        INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS route (
    from_query      TEXT    NOT NULL,
    to_query        TEXT    NOT NULL,
    meters          INTEGER NOT NULL,                   -- -1 = there is no road
    PRIMARY KEY (from_query, to_query)
);`

// Address is where a trip starts or ends. Town helps if the text alone is not found, e.g. "Marquee behind the school".
type Address struct{ Text, Town string }

func (a Address) key() string { return withoutCountry(a.Text) + "\n" + tidy(a.Town) }

// Empty reports whether there is nothing to look for.
func (a Address) Empty() bool { return tidy(a.Text) == "" && tidy(a.Town) == "" }

// Place is what the map has for an address.
type Place struct {
	Name     string
	Rough    bool // only the town or a part of the address was found
	lat, lon float64
	country  string
}

// State tells how looking for something went.
type State string

const (
	Found       State = "ok"
	Pending     State = "pending"      // being looked up
	UnknownFrom State = "unknown-from" // the map does not know the address
	UnknownTo   State = "unknown-to"
	NoRoad      State = "no-road"
	Failed      State = "failed" // no answer, it is tried again later
)

// Leg is the way from one address to another.
type Leg struct {
	State  State
	Meters int
	To     Place
}

type pair struct{ from, to Address }

// Finder looks up distances.
type Finder struct {
	db                 *sql.DB
	placeURL, routeURL string
	http               *http.Client
	pause              time.Duration
	now                func() time.Time

	mu      sync.Mutex
	queue   []pair
	running bool
	failed  map[string]time.Time // by keys of the pair
}

// New returns a finder that keeps what it finds in db.
func New(ctx context.Context, db *sql.DB) (*Finder, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	// What was only found roughly or not at all is looked up again after a start: the map or the search may be better by now.
	for _, q := range []string{
		`DELETE FROM route WHERE to_query IN (SELECT query FROM place WHERE rough = 1) OR from_query IN (SELECT query FROM place WHERE rough = 1)`,
		`DELETE FROM place WHERE rough = 1 OR lat IS NULL`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return nil, err
		}
	}
	return &Finder{
		db: db, placeURL: "https://nominatim.openstreetmap.org/search", routeURL: "https://routing.openstreetmap.de/routed-car/route/v1/driving/",
		http: &http.Client{Timeout: 20 * time.Second}, pause: pause, now: time.Now, failed: map[string]time.Time{},
	}, nil
}

// WithServer lets the finder ask another server, for tests.
func (f *Finder) WithServer(address string) *Finder {
	f.placeURL, f.routeURL, f.pause = address+"/search", address+"/route/", 0
	return f
}

// Leg returns the way between two addresses as far as it is known, and starts looking for what is not.
func (f *Finder) Leg(ctx context.Context, from, to Address) (Leg, error) {
	start, state, err := f.known(ctx, from)
	if err != nil {
		return Leg{}, err
	}
	if state == UnknownTo {
		return Leg{State: UnknownFrom}, nil
	}
	end, endState, err := f.known(ctx, to)
	if err != nil {
		return Leg{}, err
	}
	if endState == UnknownTo {
		return Leg{State: UnknownTo}, nil
	}
	if start != nil && end != nil {
		var meters int
		err := f.db.QueryRowContext(ctx, `SELECT meters FROM route WHERE from_query = ? AND to_query = ?`, from.key(), to.key()).Scan(&meters)
		if err == nil {
			if meters < 0 {
				return Leg{State: NoRoad, To: *end}, nil
			}
			return Leg{State: Found, Meters: meters, To: *end}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Leg{}, err
		}
	}
	return Leg{State: f.want(pair{from, to})}, nil
}

// Forget removes an address that is no longer used, e.g. where somebody has lived.
func (f *Finder) Forget(ctx context.Context, a Address) error {
	for _, key := range []string{a.key(), tidy(a.Text) + "\n" + tidy(a.Town)} { // older versions kept the country
		if _, err := f.db.ExecContext(ctx, `DELETE FROM route WHERE from_query = ?1 OR to_query = ?1`, key); err != nil {
			return err
		}
		if _, err := f.db.ExecContext(ctx, `DELETE FROM place WHERE query = ?`, key); err != nil {
			return err
		}
	}
	return nil
}

// known returns a place from the database; nil if it has not been looked up, with UnknownTo if the map does not have it.
func (f *Finder) known(ctx context.Context, a Address) (*Place, State, error) {
	var p Place
	var lat, lon sql.NullFloat64
	var at int64
	err := f.db.QueryRowContext(ctx, `SELECT lat, lon, country, name, rough, found_at FROM place WHERE query = ?`, a.key()).Scan(&lat, &lon, &p.country, &p.Name, &p.Rough, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Pending, nil
	}
	if err != nil {
		return nil, "", err
	}
	if !lat.Valid {
		if f.now().Sub(time.Unix(at, 0)) > retryPlace {
			return nil, Pending, nil
		}
		return nil, UnknownTo, nil
	}
	p.lat, p.lon = lat.Float64, lon.Float64
	return &p, Found, nil
}

func (p pair) key() string { return p.from.key() + "\n" + p.to.key() }

// want puts a way into the queue, unless looking for it has just failed.
func (f *Finder) want(p pair) State {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at, ok := f.failed[p.key()]; ok {
		if f.now().Sub(at) < retryError {
			return Failed
		}
		delete(f.failed, p.key())
	}
	if !slices.Contains(f.queue, p) {
		f.queue = append(f.queue, p)
	}
	if !f.running {
		f.running = true
		go f.work()
	}
	return Pending
}

// work goes through the queue. The entry being looked up stays in it, so that it is not added again meanwhile.
func (f *Finder) work() {
	for {
		f.mu.Lock()
		if len(f.queue) == 0 {
			f.running = false
			f.mu.Unlock()
			return
		}
		p := f.queue[0]
		f.mu.Unlock()
		err := f.find(context.Background(), p)
		f.mu.Lock()
		f.queue = f.queue[1:]
		if err != nil {
			// The addresses stay out of the log.
			slog.Warn("looking up a distance failed", "err", err)
			f.failed[p.key()] = f.now()
		}
		f.mu.Unlock()
	}
}

func (f *Finder) find(ctx context.Context, p pair) error {
	from, err := f.place(ctx, p.from, nil)
	if err != nil || from == nil {
		return err
	}
	to, err := f.place(ctx, p.to, from)
	if err != nil || to == nil {
		return err
	}
	meters, err := f.route(ctx, *from, *to)
	if err != nil {
		return err
	}
	_, err = f.db.ExecContext(ctx, `INSERT OR REPLACE INTO route(from_query, to_query, meters) VALUES (?, ?, ?)`, p.from.key(), p.to.key(), meters)
	return err
}

// place looks up an address, unless it is known; nil = the map does not have it.
func (f *Finder) place(ctx context.Context, a Address, near *Place) (*Place, error) {
	p, state, err := f.known(ctx, a)
	if err != nil || state != Pending {
		return p, err
	}
	for i, c := range candidates(a) {
		if p, err = f.search(ctx, c.text, near); err != nil {
			return nil, err
		}
		if p != nil {
			p.Rough = i > 0 && c.rough
			break
		}
	}
	if p == nil {
		_, err = f.db.ExecContext(ctx, `INSERT OR REPLACE INTO place(query, found_at) VALUES (?, ?)`, a.key(), f.now().Unix())
		return nil, err
	}
	if tidy(a.Text) == "" {
		p.Rough = true
	}
	_, err = f.db.ExecContext(ctx, `INSERT OR REPLACE INTO place(query, lat, lon, country, name, rough, found_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		a.key(), p.lat, p.lon, p.country, p.Name, p.Rough, f.now().Unix())
	return p, err
}

type candidate struct {
	text  string
	rough bool // no longer names the street
}

var (
	inBrackets = regexp.MustCompile(`\([^)]*\)`)
	country    = regexp.MustCompile(`(?i),\s*(deutschland|germany|österreich|austria|schweiz|switzerland)$`)
	district   = regexp.MustCompile(`^(.*\d{4,5}\s+)(\pL[^,\d-]*)-(\pL[^,\d]*)$`)
	postcode   = regexp.MustCompile(`\b\d{4,5}\s+\pL[^,\d]*`)
)

func tidy(s string) string { return strings.Trim(strings.Join(strings.Fields(s), " "), " ,") }

// withoutCountry removes the country that Google puts behind an address. Otherwise "12345 Town, Germany" would pass for an
// exact address, and at last the middle of the country would be found.
func withoutCountry(s string) string { return tidy(country.ReplaceAllString(tidy(s), "")) }

// candidates are the texts to look for, the best one first: the map does not know "Hall 3, Main Street 5, 12345 Town
// (park behind it)", but the address in it.
func candidates(a Address) []candidate {
	list := []candidate{}
	add := func(text string, rough bool) {
		text = tidy(text)
		if text != "" && !slices.ContainsFunc(list, func(c candidate) bool { return strings.EqualFold(c.text, text) }) {
			list = append(list, candidate{text, rough})
		}
	}
	text, town := withoutCountry(inBrackets.ReplaceAllString(a.Text, " ")), tidy(a.Town)
	add(text, false)
	if town != "" && text != "" && !strings.Contains(strings.ToLower(text), strings.ToLower(town)) {
		add(text+", "+town, false)
	}
	for rest := text; ; {
		// "Main Street 5, 12345 Town-District": the map may only know the town or the district.
		if m := district.FindStringSubmatch(rest); m != nil && strings.Contains(rest, ",") {
			add(m[1]+m[2], false)
			add(m[1]+m[3], false)
		}
		_, after, ok := strings.Cut(rest, ",")
		if !ok {
			break
		}
		rest = after
		add(rest, !strings.Contains(rest, ","))
	}
	add(postcode.FindString(text), true)
	add(town, true)
	return list
}

func (f *Finder) search(ctx context.Context, text string, near *Place) (*Place, error) {
	q := url.Values{"q": {text}, "format": {"jsonv2"}, "limit": {"1"}, "addressdetails": {"1"}}
	if near != nil {
		coord := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
		q.Set("viewbox", strings.Join([]string{coord(near.lon - around), coord(near.lat + around), coord(near.lon + around), coord(near.lat - around)}, ","))
		if near.country != "" {
			q.Set("countrycodes", near.country)
		}
	}
	var found []struct {
		Lat, Lon    string
		DisplayName string `json:"display_name"`
		Address     struct {
			CountryCode string `json:"country_code"`
		}
	}
	if err := f.get(ctx, f.placeURL+"?"+q.Encode(), &found); err != nil {
		return nil, err
	}
	if len(found) == 0 {
		if near != nil && near.country != "" { // a gig abroad
			return f.search(ctx, text, &Place{lat: near.lat, lon: near.lon})
		}
		return nil, nil
	}
	lat, err1 := strconv.ParseFloat(found[0].Lat, 64)
	lon, err2 := strconv.ParseFloat(found[0].Lon, 64)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	return &Place{Name: found[0].DisplayName, lat: lat, lon: lon, country: found[0].Address.CountryCode}, nil
}

// route returns the meters of the fastest way by car, -1 if there is none.
func (f *Finder) route(ctx context.Context, from, to Place) (int, error) {
	var a struct {
		Code   string
		Routes []struct{ Distance float64 }
	}
	address := fmt.Sprintf("%s%.6f,%.6f;%.6f,%.6f?overview=false", f.routeURL, from.lon, from.lat, to.lon, to.lat)
	if err := f.get(ctx, address, &a); err != nil {
		return 0, err
	}
	if a.Code != "Ok" || len(a.Routes) == 0 {
		return -1, nil
	}
	return int(a.Routes[0].Distance + .5), nil
}

func (f *Finder) get(ctx context.Context, address string, to any) error {
	time.Sleep(f.pause) // there is one worker, so this keeps to the limit of the services
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := f.http.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) { // without the address, which would end up in the log
			return u.Err
		}
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	// The router answers 400 with a code if there is no road.
	if res.StatusCode != http.StatusOK && !(res.StatusCode == http.StatusBadRequest && strings.Contains(string(body), `"NoRoute"`)) {
		return fmt.Errorf("%s answers %s", req.URL.Host, res.Status)
	}
	return json.Unmarshal(body, to)
}
