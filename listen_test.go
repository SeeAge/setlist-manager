package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListenWithoutLoginOnlyLocally(t *testing.T) {
	for _, addr := range []string{":0", "0.0.0.0:0"} {
		list, err := listen(addr, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range list {
			if !l.Addr().(*net.TCPAddr).IP.IsLoopback() {
				t.Errorf("%s: open to the network on %s", addr, l.Addr())
			}
			l.Close()
		}
	}
	list, err := listen(":0", true)
	if err != nil {
		t.Fatal(err)
	}
	defer list[0].Close()
	if ip := list[0].Addr().(*net.TCPAddr).IP; !ip.IsUnspecified() {
		t.Errorf("with login the network must get in, listening on %s", ip)
	}
}

func TestLocalHostOnly(t *testing.T) {
	h := localHostOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for host, want := range map[string]int{
		"localhost:8080": 200, "LOCALHOST": 200, "127.0.0.1:8080": 200, "[::1]:8080": 200, "[::1]": 200,
		"evil.example": 403, "evil.example:8080": 403, "localhost.evil.example:8080": 403, "192.168.1.5:8080": 403, "": 403,
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("host %q: %d, want %d", host, rec.Code, want)
		}
	}
}
