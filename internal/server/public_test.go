package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/gcal"
)

func TestPublicPages(t *testing.T) {
	store, err := accounts.Open(t.Context(), t.TempDir()+"/users.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := func(op Operator, calendar bool) http.Handler {
		b := testBand(t, "first-band", "First Band")
		if calendar {
			b.Calendar = gcal.NewSync(gcal.NewClient("id", "secret"), b.Editor)
			t.Cleanup(func() { b.Calendar.Close() })
		}
		h, err := New(Config{Bands: []Band{b}, UI: fstest.MapFS{}, Accounts: store, RequireLogin: true, Operator: op})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	get := func(h http.Handler, path, language string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Accept-Language", language)
		return do(h, req)
	}
	h := server(Operator{Name: "Mia <Example>", Contact: "mia@example.org"}, true)
	for _, c := range []struct{ path, language, want string }{
		{"/privacy", "de-DE,de;q=0.9,en;q=0.8", "Datenschutzerklärung des"},
		{"/privacy", "fr", "Limited Use requirements"},
		{"/privacy?lang=en", "de", "Google user data"},
		{"/about", "de", `href="/privacy?lang=de"`},
		{"/about", "en", `href="/privacy?lang=en"`},
	} {
		w := get(h, c.path, c.language)
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, c.want) || !strings.Contains(body, "</html>") ||
			!strings.Contains(body, "Mia &lt;Example&gt;") || !strings.Contains(body, `href="mailto:mia@example.org"`) {
			t.Errorf("%s in %s: %d\n%s", c.path, c.language, w.Code, body)
		}
	}
	if body := get(server(Operator{Name: "Mia", Contact: "Phone 123"}, false), "/privacy", "en").Body.String(); strings.Contains(body, "Google") || !strings.Contains(body, "Phone 123") {
		t.Errorf("without a calendar: %s", body)
	}
	// The app asks with HEAD whether there is a policy to link to.
	if w := do(h, httptest.NewRequest("HEAD", "/privacy", nil)); w.Code != http.StatusOK {
		t.Errorf("HEAD: %d", w.Code)
	}
	if w := get(server(Operator{Name: "Mia"}, true), "/privacy", "en"); w.Code != http.StatusNotFound {
		t.Errorf("without a contact: %d", w.Code)
	}
}
