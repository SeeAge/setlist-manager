package distance

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
)

func TestCandidates(t *testing.T) {
	for _, c := range []struct {
		a    Address
		want string
	}{
		{Address{"Main Street 5, 12345 Springfield", "Springfield"}, "Main Street 5, 12345 Springfield|12345 Springfield*|Springfield*"},
		{Address{"Hall 3, Main Street 5,  12345 Springfield (park behind it)", ""}, "Hall 3, Main Street 5, 12345 Springfield|Main Street 5, 12345 Springfield|12345 Springfield*"},
		{Address{"Inn, Main Street 5, 12345 Springfield, Germany", ""}, "Inn, Main Street 5, 12345 Springfield|Main Street 5, 12345 Springfield|12345 Springfield*"},
		{Address{"Main Street 5, 12345 Springfield-Mill Creek", "Springfield"}, "Main Street 5, 12345 Springfield-Mill Creek|Main Street 5, 12345 Springfield|Main Street 5, 12345 Mill Creek|12345 Springfield-Mill Creek*|Springfield*"},
		{Address{"Market square of 12345 Springfield", "Springfield"}, "Market square of 12345 Springfield|12345 Springfield*|Springfield*"},
		{Address{"Marquee", "Springfield"}, "Marquee|Marquee, Springfield|Springfield*"},
		{Address{"", "Springfield"}, "Springfield*"},
		{Address{" , ", ""}, ""},
	} {
		got := []string{}
		for _, x := range candidates(c.a) {
			if x.rough {
				x.text += "*"
			}
			got = append(got, x.text)
		}
		if s := strings.Join(got, "|"); s != c.want {
			t.Errorf("%q: %s", c.a, s)
		}
	}
}

func TestLeg(t *testing.T) {
	var mu sync.Mutex
	asked, down := []string{}, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !strings.HasPrefix(r.UserAgent(), "Setlist-Manager") {
			t.Errorf("user agent %q", r.UserAgent())
		}
		if down {
			http.Error(w, "busy", 503)
			return
		}
		if r.URL.Path != "/search" {
			asked = append(asked, r.URL.Path)
			if strings.Contains(r.URL.Path, "9.000000") {
				w.WriteHeader(400)
				io.WriteString(w, `{"code":"NoRoute","message":"x"}`)
				return
			}
			io.WriteString(w, `{"code":"Ok","routes":[{"distance":12345.6}]}`)
			return
		}
		q := r.URL.Query()
		asked = append(asked, q.Get("q")+" "+q.Get("countrycodes"))
		if lon := map[string]string{"Home 1": "8", "Springfield": "8.5", "Island": "9"}[q.Get("q")]; lon != "" {
			fmt.Fprintf(w, `[{"lat":"50.5","lon":"%s","display_name":"%s on the map","address":{"country_code":"de"}}]`, lon, q.Get("q"))
			return
		}
		io.WriteString(w, `[]`)
	}))
	defer server.Close()
	ctx := context.Background()
	d, err := db.Connect(filepath.Join(t.TempDir(), "x.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f, err := New(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	f.WithServer(server.URL)
	now := time.Now()
	f.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	wait := func(from, to Address) Leg {
		t.Helper()
		for range 500 {
			l, err := f.Leg(ctx, from, to)
			if err != nil {
				t.Fatal(err)
			}
			if l.State != Pending {
				return l
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("still pending")
		return Leg{}
	}
	home := Address{Text: "Home 1"}
	marquee := Address{"Marquee", "Springfield"}

	if l := wait(home, marquee); l.State != Found || l.Meters != 12346 || !l.To.Rough || l.To.Name != "Springfield on the map" {
		t.Errorf("%+v", l)
	}
	// First in the country of the start, then anywhere.
	want := "Home 1 |Marquee de|Marquee |Marquee, Springfield de|Marquee, Springfield |Springfield de|/route/8.000000,50.500000;8.500000,50.500000"
	if got := strings.Join(asked, "|"); got != want {
		t.Errorf("asked %s", got)
	}
	asked = nil
	if l := wait(home, marquee); l.Meters != 12346 || len(asked) > 0 {
		t.Errorf("asked again: %v", asked)
	}
	if l := wait(home, Address{Text: "Island"}); l.State != NoRoad {
		t.Errorf("%+v", l)
	}
	if l := wait(home, Address{Text: "Nowhere"}); l.State != UnknownTo {
		t.Errorf("%+v", l)
	}
	if l := wait(Address{Text: "Nowhere"}, home); l.State != UnknownFrom {
		t.Errorf("%+v", l)
	}

	// After a start only what was found exactly is still known.
	if _, err := New(ctx, d); err != nil {
		t.Fatal(err)
	}
	var places, routes int
	d.QueryRow(`SELECT (SELECT count(*) FROM place), (SELECT count(*) FROM route)`).Scan(&places, &routes)
	if places != 2 || routes != 1 { // home and the island
		t.Errorf("after a start: %d places, %d routes", places, routes)
	}

	// Without an answer it is tried again, but not at once.
	set := func(v bool, later time.Duration) { mu.Lock(); down, now = v, now.Add(later); mu.Unlock() }
	set(true, 0)
	if err := f.Forget(ctx, home); err != nil {
		t.Fatal(err)
	}
	if l := wait(home, marquee); l.State != Failed {
		t.Errorf("%+v", l)
	}
	set(false, 0)
	if l := wait(home, marquee); l.State != Failed {
		t.Errorf("at once: %+v", l)
	}
	set(false, retryError)
	if l := wait(home, marquee); l.State != Found {
		t.Errorf("later: %+v", l)
	}
}
