package server

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Login throttling: after maxFailures wrong passwords from one client within failureWindow,
// that client gets 429 until the window has passed. This makes guessing passwords over the
// internet impractical. Devices that are already signed in are not affected.
const (
	maxFailures   = 10
	failureWindow = 15 * time.Minute
)

type loginGuard struct {
	mu       sync.Mutex
	failures map[string]*failureCount
	now      func() time.Time
}

type failureCount struct {
	n     int
	first time.Time
}

func newLoginGuard() *loginGuard {
	return &loginGuard{failures: map[string]*failureCount{}, now: time.Now}
}

// blocked reports whether ip is locked out and for how long.
func (g *loginGuard) blocked(ip string) (time.Duration, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f := g.failures[ip]
	if f == nil {
		return 0, false
	}
	left := failureWindow - g.now().Sub(f.first)
	if left <= 0 {
		delete(g.failures, ip)
		return 0, false
	}
	return left, f.n >= maxFailures
}

func (g *loginGuard) fail(ip string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if len(g.failures) > 10000 { // keep memory bounded
		for k, f := range g.failures {
			if now.Sub(f.first) > failureWindow {
				delete(g.failures, k)
			}
		}
	}
	f := g.failures[ip]
	if f == nil || now.Sub(f.first) > failureWindow {
		f = &failureCount{first: now}
		g.failures[ip] = f
	}
	f.n++
	return f.n
}

func (g *loginGuard) succeed(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.failures, ip)
}

// clientIP is the address of the client. Behind the Synology reverse proxy every request
// comes from the proxy, so X-Forwarded-For / X-Real-IP are used when the direct peer is in a
// private network (the proxy) – headers from public peers are ignored.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	if peer == nil || !(peer.IsLoopback() || peer.IsPrivate()) {
		return host
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != nil {
		return ip.String()
	}
	return host
}

// guardKey is what wrong passwords are counted by: the address of the client. With IPv6 a single connection
// has a whole /64 network of addresses to choose from, so that counts as one.
func guardKey(r *http.Request) string {
	ip := clientIP(r)
	if v6 := net.ParseIP(ip); v6 != nil && v6.To4() == nil {
		return v6.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return ip
}

func tooManyAttempts(w http.ResponseWriter, left time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
	httpError(w, http.StatusTooManyRequests, msg.New("too many wrong passwords, please try again in {n} minutes", "n", int(left.Minutes())+1))
}

func logFailedLogin(ip string, n int) {
	slog.Warn("login failed", "ip", ip, "attempt", n)
}

// sameOrigin blocks cross-site writes (CSRF). The session cookie is SameSite=Lax; as a
// second line of defense, changing requests must come from the app's own pages.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !isSameOrigin(r) {
			httpError(w, http.StatusForbidden, msg.New("request from another site refused"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isSameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "same-site", "cross-site":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // not sent by a browser (old browsers send Sec-Fetch-Site or Origin)
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := r.Host
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" {
		host = fwd
	}
	return strings.EqualFold(u.Host, host)
}
