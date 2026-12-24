package main

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
)

// listen opens the ports for addr. Without login everybody is admin, so then only this computer gets in,
// whatever host addr names; both loopback addresses, because browsers try either for "localhost".
func listen(addr string, login bool) ([]net.Listener, error) {
	if login {
		l, err := net.Listen("tcp", addr)
		return []net.Listener{l}, err
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return nil, err
	}
	list := []net.Listener{l}
	if _, port, err = net.SplitHostPort(l.Addr().String()); err != nil { // the real one, if port was 0
		return list, err
	}
	if l, err := net.Listen("tcp", net.JoinHostPort("::1", port)); err != nil {
		slog.Debug("no IPv6 on this computer", "err", err)
	} else {
		list = append(list, l)
	}
	return list, nil
}

// serve answers requests on all listeners until one of them fails.
func serve(srv *http.Server, listeners []net.Listener) error {
	failed := make(chan error, len(listeners))
	for _, l := range listeners {
		go func() { failed <- srv.Serve(l) }()
	}
	return errors.Join(<-failed, srv.Close())
}

// localHostOnly refuses requests under any other name than this computer's own. Otherwise a website could point its
// domain to 127.0.0.1 and use the app without login in the browser of the user (DNS rebinding).
func localHostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalHost(r.Host) {
			http.Error(w, "Without a password (SV_AUTH_PASSWORD) the app is only available as http://localhost on this computer.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil { // without port
		host = strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}
