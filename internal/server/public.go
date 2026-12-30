package server

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"strings"
)

// Operator is who runs this server, for the pages anybody may read without signing in. Google asks for them before an
// app may use the calendar for good: a page that describes the app and a privacy policy, on the domain of the app.
type Operator struct {
	Name    string // person or organization, also with its address
	Contact string // e-mail address, or anything else to reach the operator by
}

//go:embed pages/*.html
var pageFiles embed.FS

var pages = template.Must(template.ParseFS(pageFiles, "pages/*.html"))

// registerPublicPages adds /about and /privacy in English and German. sw.js lets them through to the server.
func registerPublicPages(mux *http.ServeMux, op Operator, calendar, nextcloud, distances bool) {
	for _, name := range []string{"about", "privacy"} {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
			language := pageLanguage(r)
			var out bytes.Buffer
			err := pages.ExecuteTemplate(&out, name+"."+language+".html", struct {
				Operator
				Page, Language, Mail string
				Calendar, Nextcloud  bool
				Distances            bool
			}{op, name, language, mailOf(op.Contact), calendar, nextcloud, distances})
			if err != nil {
				httpError(w, http.StatusInternalServerError, err)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Vary", "Accept-Language")
			w.Write(out.Bytes())
		})
	}
}

// pageLanguage is the one in the address (?lang=de), else the first the browser asks for that there is.
func pageLanguage(r *http.Request) string {
	for _, tag := range append([]string{r.URL.Query().Get("lang")}, strings.Split(r.Header.Get("Accept-Language"), ",")...) {
		tag = strings.ToLower(strings.TrimSpace(tag))
		for _, language := range []string{"en", "de"} {
			if strings.HasPrefix(tag, language) {
				return language
			}
		}
	}
	return "en"
}

// mailOf is the contact if it is an e-mail address, which then becomes a link.
func mailOf(contact string) string {
	if strings.Contains(contact, "@") && !strings.ContainsAny(contact, " ,;/<>") {
		return contact
	}
	return ""
}
