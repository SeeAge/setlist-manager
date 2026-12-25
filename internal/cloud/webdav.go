// Package cloud keeps the MP3s of a band in step with a folder in a Nextcloud, over WebDAV.
package cloud

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

// fileTimeout is how long one file may take, also over a slow line.
const fileTimeout = 30 * time.Minute

var (
	errNotFound = errors.New("not found in the Nextcloud")
	errChanged  = errors.New("changed in the Nextcloud in the meantime")
)

// Client talks to the files of one Nextcloud account.
type Client struct {
	base       *url.URL // …/remote.php/dav/files/<user>
	user, pass string
	http       *http.Client
}

// NewClient makes a client for the Nextcloud at address, e.g. "https://cloud.example.com".
// pass should be an app password.
func NewClient(address, user, pass string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return nil, errors.New("the address of the Nextcloud must look like https://cloud.example.com")
	}
	if user == "" || pass == "" {
		return nil, errors.New("user name or app password of the Nextcloud is missing")
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 2 * time.Minute
	return &Client{base: u.JoinPath("remote.php/dav/files", url.PathEscape(user)), user: user, pass: pass, http: &http.Client{
		Transport: tr,
		// Following would turn an upload into a download and could send the password elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// remote is a file or folder in the Nextcloud.
type remote struct {
	path string // relative to the folder it was listed for
	dir  bool
	etag string
	id   string // stays the same when the file is renamed or moved
	size int64
	mod  time.Time
}

// at is the address of a path below the account's files.
func (c *Client) at(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return c.base.JoinPath(parts...).String()
}

// do sends a request and turns every answer but 2xx into an error.
func (c *Client) do(ctx context.Context, method, p string, body io.Reader, header map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.at(p), body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.user, c.pass)
	for k, v := range header {
		if k == "Content-Length" {
			req.ContentLength, _ = strconv.ParseInt(v, 10, 64)
			continue
		}
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, &offline{msg.New("Nextcloud not reachable: {error}", "error", err)}
	}
	if res.StatusCode/100 == 2 {
		return res, nil
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, errNotFound
	case res.StatusCode == http.StatusPreconditionFailed:
		return nil, errChanged
	case res.StatusCode == http.StatusUnauthorized:
		return nil, &offline{msg.New("the Nextcloud does not accept the user name or the app password")}
	case res.StatusCode == http.StatusInsufficientStorage:
		return nil, msg.New("there is no space left in the Nextcloud")
	case res.StatusCode/100 == 3:
		return nil, &offline{msg.New("the address of the Nextcloud leads to {address}, please enter that one", "address", res.Header.Get("Location"))}
	case res.StatusCode == http.StatusServiceUnavailable, res.StatusCode == http.StatusTooManyRequests, res.StatusCode == http.StatusBadGateway:
		return nil, &offline{msg.New("the Nextcloud is not available at the moment ({status})", "status", res.Status)}
	}
	return nil, msg.New("the Nextcloud refuses this ({status})", "status", res.Status)
}

// offline: nothing else will work either, so the sync stops here and tries again later.
type offline struct{ error }

func (e *offline) Unwrap() error { return e.error }

const properties = `<?xml version="1.0"?><d:propfind xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:prop>` +
	`<d:resourcetype/><d:getetag/><d:getcontentlength/><d:getlastmodified/><oc:fileid/></d:prop></d:propfind>`

type multistatus struct {
	Responses []struct {
		Href  string `xml:"DAV: href"`
		Stats []struct {
			Status string `xml:"DAV: status"`
			Prop   struct {
				Folder *struct{} `xml:"DAV: resourcetype>collection"`
				ETag   string    `xml:"DAV: getetag"`
				Size   int64     `xml:"DAV: getcontentlength"`
				Mod    string    `xml:"DAV: getlastmodified"`
				ID     string    `xml:"http://owncloud.org/ns fileid"`
			} `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

// propfind lists p (path "") and, with depth 1, what lies directly in it.
func (c *Client) propfind(ctx context.Context, p, depth string) ([]remote, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := c.do(ctx, "PROPFIND", p, strings.NewReader(properties), map[string]string{"Depth": depth, "Content-Type": "application/xml"})
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var ms multistatus
	if err := xml.NewDecoder(res.Body).Decode(&ms); err != nil || res.StatusCode != http.StatusMultiStatus {
		return nil, &offline{msg.New("this address does not answer like a Nextcloud")}
	}
	top, err := url.Parse(c.at(p))
	if err != nil {
		return nil, err
	}
	prefix := strings.TrimSuffix(top.Path, "/")
	var list []remote
	for _, r := range ms.Responses {
		href, err := url.Parse(r.Href)
		if err != nil {
			return nil, err
		}
		rel, ok := strings.CutPrefix(strings.TrimSuffix(href.Path, "/"), prefix)
		if !ok {
			return nil, fmt.Errorf("unexpected path %q in the answer of the Nextcloud", href.Path)
		}
		f := remote{path: strings.TrimPrefix(rel, "/")}
		for _, s := range r.Stats {
			if !strings.Contains(s.Status, " 200") {
				continue
			}
			f.dir, f.size, f.id = s.Prop.Folder != nil, s.Prop.Size, s.Prop.ID
			f.etag = strings.Trim(strings.TrimPrefix(s.Prop.ETag, "W/"), `"`)
			f.mod, _ = http.ParseTime(s.Prop.Mod)
		}
		list = append(list, f)
	}
	return list, nil
}

// folders returns the names of the folders in p.
func (c *Client) folders(ctx context.Context, p string) (names []string, files int, err error) {
	list, err := c.propfind(ctx, p, "1")
	names = []string{}
	for _, f := range list {
		switch {
		case f.path == "":
			if !f.dir {
				return nil, 0, errNotFound
			}
		case f.dir && !media.SkipFolder(f.path):
			names = append(names, f.path)
		case !f.dir && isAudio(f.path):
			files++
		}
	}
	return names, files, err
}

func isAudio(p string) bool {
	return !strings.HasPrefix(path.Base(p), ".") && media.AudioExt[strings.ToLower(path.Ext(p))] != ""
}

// tree returns all audio files below folder by path. An error in any subfolder is an error of the whole:
// a file that is only not listed must not look like a deleted one.
func (c *Client) tree(ctx context.Context, folder string) (map[string]remote, error) {
	found := map[string]remote{}
	open := []string{""}
	for len(open) > 0 {
		dir := open[len(open)-1]
		open = open[:len(open)-1]
		list, err := c.propfind(ctx, path.Join(folder, dir), "1")
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			if f.path == "" {
				continue
			}
			name := f.path
			f.path = path.Join(dir, name)
			switch {
			case f.dir && !media.SkipFolder(name):
				open = append(open, f.path)
			case !f.dir && isAudio(name):
				if f.etag == "" {
					return nil, fmt.Errorf("the Nextcloud gives no version for %q", f.path)
				}
				found[f.path] = f
			}
		}
	}
	return found, nil
}

// stat returns one file.
func (c *Client) stat(ctx context.Context, p string) (remote, error) {
	list, err := c.propfind(ctx, p, "0")
	if err != nil {
		return remote{}, err
	}
	if len(list) != 1 {
		return remote{}, errNotFound
	}
	return list[0], nil
}

func (c *Client) get(ctx context.Context, p, etag string) (io.ReadCloser, error) {
	res, err := c.do(ctx, http.MethodGet, p, nil, ifMatch(etag))
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

func ifMatch(etag string) map[string]string { return map[string]string{"If-Match": `"` + etag + `"`} }

// put stores a file; etag is the version it replaces, "" = it must be new.
func (c *Client) put(ctx context.Context, p string, body io.Reader, size int64, mod time.Time, etag string) error {
	header := map[string]string{"If-None-Match": "*"}
	if etag != "" {
		header = ifMatch(etag)
	}
	header["Content-Length"] = strconv.FormatInt(size, 10)
	header["X-OC-MTime"] = strconv.FormatInt(mod.Unix(), 10)
	return c.done(c.do(ctx, http.MethodPut, p, body, header))
}

func (c *Client) remove(ctx context.Context, p, etag string) error {
	return c.done(c.do(ctx, http.MethodDelete, p, nil, ifMatch(etag)))
}

func (c *Client) move(ctx context.Context, from, to, etag string) error {
	header := ifMatch(etag)
	header["Destination"], header["Overwrite"] = c.at(to), "F"
	return c.done(c.do(ctx, "MOVE", from, nil, header))
}

func (c *Client) done(res *http.Response, err error) error {
	if err == nil {
		res.Body.Close()
	}
	return err
}

// makeFolders makes the folders of the file p below folder, which exists.
func (c *Client) makeFolders(ctx context.Context, folder, p string) error {
	dir := path.Dir(p)
	if dir == "." {
		return nil
	}
	if _, err := c.stat(ctx, path.Join(folder, dir)); !errors.Is(err, errNotFound) {
		return err
	}
	if err := c.makeFolders(ctx, folder, dir); err != nil {
		return err
	}
	return c.done(c.do(ctx, "MKCOL", path.Join(folder, dir), nil, nil))
}
