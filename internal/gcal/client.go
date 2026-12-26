// Package gcal writes the gigs of a band into a Google calendar and reads the entries of that calendar.
package gcal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

// Client is the access of this installation to Google: an OAuth client of the type "web application". Each band signs in
// with a Google account of its own choice. A service account would not do, Google does not let it invite anybody.
type Client struct {
	id, secret                string
	authURL, tokenURL, apiURL string
	http                      *http.Client

	mu     sync.Mutex
	access map[string]accessToken // by refresh token
}

type accessToken struct {
	value   string
	expires time.Time
}

// Reading the list of calendars, and reading and writing entries.
const scopes = "https://www.googleapis.com/auth/calendar.calendarlist.readonly https://www.googleapis.com/auth/calendar.events"

const maxAnswer = 16 << 20

var (
	// ErrSignIn: Google no longer accepts the sign-in of the band.
	ErrSignIn    = msg.New("Google no longer accepts the sign-in; please connect the calendar again")
	errNotFound  = errors.New("not found")
	errExists    = errors.New("exists already")
	errLimit     = msg.New("Google accepts no more requests at the moment")
	errNoRefresh = msg.New("Google did not allow lasting access; please try again")
	errScopes    = msg.New("please tick all permissions when signing in with Google")
)

// NewClient returns the access with the ID and the secret of the OAuth client.
func NewClient(id, secret string) *Client {
	return &Client{
		id: id, secret: secret,
		authURL: "https://accounts.google.com/o/oauth2/v2/auth", tokenURL: "https://oauth2.googleapis.com/token",
		apiURL: "https://www.googleapis.com/calendar/v3",
		http:   &http.Client{Timeout: 30 * time.Second}, access: map[string]accessToken{},
	}
}

// WithServer lets the client talk to another server than Google, for tests.
func (c *Client) WithServer(address string) *Client {
	c.authURL, c.tokenURL, c.apiURL = address+"/auth", address+"/token", address+"/api"
	return c
}

// SignInURL is the page at Google where the user allows the access. Google then leads back to redirect.
func (c *Client) SignInURL(state, redirect string) string {
	return c.authURL + "?" + url.Values{
		"client_id": {c.id}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {scopes}, "state": {state},
		"access_type": {"offline"}, "prompt": {"consent"}, // both are needed for a refresh token
	}.Encode()
}

type tokenAnswer struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int    `json:"expires_in"`
	Scope   string `json:"scope"`
	Error   string `json:"error"`
	Text    string `json:"error_description"`
}

func (c *Client) token(ctx context.Context, form url.Values) (tokenAnswer, error) {
	form.Set("client_id", c.id)
	form.Set("client_secret", c.secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return tokenAnswer{}, unreachable(err)
	}
	defer res.Body.Close()
	var a tokenAnswer
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&a); err != nil {
		return a, fmt.Errorf("Google: status %d: %w", res.StatusCode, err)
	}
	switch {
	case a.Error == "invalid_grant":
		return a, ErrSignIn
	case res.StatusCode != http.StatusOK || a.Access == "":
		return a, fmt.Errorf("Google: %s %s", a.Error, a.Text)
	}
	return a, nil
}

// unreachable leaves out the address, which may contain an ID.
func unreachable(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return msg.New("Google cannot be reached: {error}", "error", err)
}

// SignIn exchanges the code from the sign-in for a refresh token, which stays valid.
func (c *Client) SignIn(ctx context.Context, code, redirect string) (string, error) {
	a, err := c.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}})
	if err != nil {
		return "", err
	}
	granted := strings.Fields(a.Scope)
	for _, want := range strings.Fields(scopes) {
		found := false
		for _, g := range granted {
			found = found || g == want
		}
		if !found {
			return "", errScopes
		}
	}
	if a.Refresh == "" {
		return "", errNoRefresh
	}
	return a.Refresh, nil
}

func (c *Client) accessFor(ctx context.Context, refresh string) (string, error) {
	c.mu.Lock()
	known := c.access[refresh]
	c.mu.Unlock()
	if time.Until(known.expires) > time.Minute {
		return known.value, nil
	}
	a, err := c.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.access[refresh] = accessToken{a.Access, time.Now().Add(time.Duration(a.Expires) * time.Second)}
	c.mu.Unlock()
	return a.Access, nil
}

// call sends a request to the calendar API; in and out are JSON or nil.
func (c *Client) call(ctx context.Context, refresh, method, path string, query url.Values, in, out any) error {
	token, err := c.accessFor(ctx, refresh)
	if err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	address := c.apiURL + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return unreachable(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return unreachable(err)
	}
	if res.StatusCode/100 == 2 {
		if out == nil || len(data) == 0 {
			return nil
		}
		return json.Unmarshal(data, out)
	}
	var e struct {
		Error struct {
			Message string
			Errors  []struct{ Reason string }
		}
	}
	json.Unmarshal(data, &e)
	reason := ""
	if len(e.Error.Errors) > 0 {
		reason = e.Error.Errors[0].Reason
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		c.mu.Lock()
		delete(c.access, refresh)
		c.mu.Unlock()
		return ErrSignIn
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return errNotFound
	case res.StatusCode == http.StatusConflict:
		return errExists
	case res.StatusCode == http.StatusTooManyRequests || strings.Contains(strings.ToLower(reason), "limitexceeded"):
		return errLimit
	}
	return fmt.Errorf("Google: status %d: %s", res.StatusCode, e.Error.Message)
}

// Calendar is a calendar of the account that the app may write to.
type Calendar struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	TimeZone string `json:"-"`
}

func (c *Client) calendars(ctx context.Context, refresh string) ([]Calendar, error) {
	list := []Calendar{}
	for page := ""; ; {
		q := url.Values{"minAccessRole": {"writer"}, "maxResults": {"250"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var a struct {
			NextPageToken string
			Items         []struct{ ID, Summary, SummaryOverride, TimeZone string }
		}
		if err := c.call(ctx, refresh, http.MethodGet, "/users/me/calendarList", q, nil, &a); err != nil {
			return nil, err
		}
		for _, i := range a.Items {
			name := i.SummaryOverride
			if name == "" {
				name = i.Summary
			}
			list = append(list, Calendar{i.ID, name, i.TimeZone})
		}
		if page = a.NextPageToken; page == "" {
			return list, nil
		}
	}
}

// when is the start or end of an entry. On a change from a time to a whole day the other fields have to be null.
type when struct {
	Date     *string `json:"date"`
	DateTime *string `json:"dateTime"`
	TimeZone *string `json:"timeZone"`
}

// attendee is a guest with all fields Google has, so that writing the list back keeps the answers.
type attendee map[string]any

func (a attendee) email() string {
	s, _ := a["email"].(string)
	return strings.ToLower(s)
}

// item is an entry in the calendar as Google has it, with the fields the app uses.
type item struct {
	ID           string      `json:"id,omitempty"`
	Status       string      `json:"status,omitempty"`
	Summary      string      `json:"summary"`
	Description  string      `json:"description"`
	Location     string      `json:"location"`
	Transparency string      `json:"transparency,omitempty"`
	Start        when        `json:"start"`
	End          when        `json:"end"`
	Attendees    *[]attendee `json:"attendees,omitempty"`
	Creator      *struct {
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
	} `json:"creator,omitempty"`
	HTMLLink string `json:"htmlLink,omitempty"`
}

// eventPath is the address of an entry with id "/<id>", or of all with "".
func eventPath(calendar, id string) string {
	return "/calendars/" + url.PathEscape(calendar) + "/events" + id
}

// mails is the parameter that decides whether Google writes to the guests.
func mails(send bool) url.Values {
	if send {
		return url.Values{"sendUpdates": {"all"}}
	}
	return url.Values{"sendUpdates": {"none"}}
}

// items returns the entries that touch the time from from to to, a repeated one several times.
func (c *Client) items(ctx context.Context, refresh, calendar, zone string, from, to time.Time) ([]item, error) {
	list := []item{}
	for page := ""; ; {
		q := url.Values{
			"singleEvents": {"true"}, "orderBy": {"startTime"}, "maxResults": {"2500"}, "timeZone": {zone},
			"timeMin": {from.Format(time.RFC3339)}, "timeMax": {to.Format(time.RFC3339)},
		}
		if page != "" {
			q.Set("pageToken", page)
		}
		var a struct {
			NextPageToken string
			Items         []item
		}
		if err := c.call(ctx, refresh, http.MethodGet, eventPath(calendar, ""), q, nil, &a); err != nil {
			return nil, err
		}
		list = append(list, a.Items...)
		if page = a.NextPageToken; page == "" {
			return list, nil
		}
	}
}
