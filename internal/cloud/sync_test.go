package cloud

import (
	"crypto/md5"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
)

// nextcloud is a WebDAV server that behaves like a Nextcloud as far as the client needs it.
type nextcloud struct {
	mu     sync.Mutex
	files  map[string]*node // path below the account
	nextID int
	down   bool
	log    []string // changes made over WebDAV
}

type node struct {
	id   int
	dir  bool
	data string
	mod  time.Time
	rev  int
}

func (n *node) etag() string { return fmt.Sprintf("%x", md5.Sum(fmt.Append(nil, n.id, n.rev, n.data))) }

func (nc *nextcloud) put(p, data string, mod time.Time) {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	nc.set(p, data, mod)
}

func (nc *nextcloud) set(p, data string, mod time.Time) {
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		if nc.files[d] == nil {
			nc.nextID++
			nc.files[d] = &node{id: nc.nextID, dir: true}
		}
	}
	if f := nc.files[p]; f != nil {
		f.data, f.mod, f.rev = data, mod, f.rev+1
		return
	}
	nc.nextID++
	nc.files[p] = &node{id: nc.nextID, data: data, mod: mod}
}

func (nc *nextcloud) rename(from, to string) {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	for p, f := range nc.files {
		if p == from || strings.HasPrefix(p, from+"/") {
			delete(nc.files, p)
			nc.files[to+strings.TrimPrefix(p, from)] = f
		}
	}
}

func (nc *nextcloud) remove(p string) {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	for q := range nc.files {
		if q == p || strings.HasPrefix(q, p+"/") {
			delete(nc.files, q)
		}
	}
}

// list returns the files as "path=content".
func (nc *nextcloud) list() string {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	var out []string
	for p, f := range nc.files {
		if !f.dir {
			out = append(out, p+"="+f.data)
		}
	}
	slices.Sort(out)
	return strings.Join(out, "|")
}

const davRoot = "/cloud/remote.php/dav/files/me@home/"

func (nc *nextcloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	if u, p, _ := r.BasicAuth(); u != "me@home" || p != "app-pw" {
		w.WriteHeader(401)
		return
	}
	if nc.down {
		w.WriteHeader(503)
		return
	}
	p, ok := strings.CutPrefix(strings.TrimSuffix(r.URL.Path, "/")+"/", davRoot)
	if !ok {
		w.WriteHeader(404)
		return
	}
	p = strings.TrimSuffix(p, "/")
	f := nc.files[p]
	if m := r.Header.Get("If-Match"); m != "" && (f == nil || m != `"`+f.etag()+`"`) || r.Header.Get("If-None-Match") == "*" && f != nil {
		w.WriteHeader(412)
		return
	}
	if r.Method != "PUT" && r.Method != "MKCOL" && f == nil {
		w.WriteHeader(404)
		return
	}
	if r.Method != "PROPFIND" && r.Method != "GET" {
		nc.log = append(nc.log, r.Method+" "+p)
	}
	switch r.Method {
	case "PROPFIND":
		w.WriteHeader(207)
		fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">`)
		for q, g := range nc.files {
			if q != p && (r.Header.Get("Depth") != "1" || q == "" || strings.TrimPrefix(path.Dir(q), ".") != p) {
				continue
			}
			href := (&url.URL{Path: davRoot + q}).EscapedPath()
			kind := ""
			if g.dir {
				href, kind = href+"/", "<d:collection/>"
			}
			fmt.Fprint(w, `<d:response><d:href>`)
			xml.EscapeText(w, []byte(href))
			fmt.Fprintf(w, `</d:href><d:propstat><d:prop><d:resourcetype>%s</d:resourcetype><d:getetag>&quot;%s&quot;</d:getetag><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>%s</d:getlastmodified><oc:fileid>%d</oc:fileid></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat><d:propstat><d:prop/><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat></d:response>`,
				kind, g.etag(), len(g.data), g.mod.UTC().Format(http.TimeFormat), g.id)
		}
		fmt.Fprint(w, `</d:multistatus>`)
	case "GET":
		io.WriteString(w, f.data)
	case "PUT", "MKCOL":
		if d := path.Dir(p); d != "." && nc.files[d] == nil {
			w.WriteHeader(409)
			return
		}
		data, _ := io.ReadAll(r.Body)
		sec, _ := strconv.ParseInt(r.Header.Get("X-OC-MTime"), 10, 64)
		nc.set(p, string(data), time.Unix(sec, 0))
		nc.files[p].dir = r.Method == "MKCOL"
		w.WriteHeader(201)
	case "DELETE":
		delete(nc.files, p)
		w.WriteHeader(204)
	case "MOVE":
		dest, _ := url.Parse(r.Header.Get("Destination"))
		to := strings.TrimPrefix(dest.Path, davRoot)
		if nc.files[to] != nil {
			w.WriteHeader(412)
			return
		}
		delete(nc.files, p)
		nc.files[to] = f
		w.WriteHeader(201)
	}
}

type fixture struct {
	*Sync
	t   *testing.T
	nc  *nextcloud
	own string
}

var day = time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)

func newFixture(t *testing.T) *fixture {
	t.Helper()
	nc := &nextcloud{files: map[string]*node{"": {dir: true}}}
	nc.put("Music/Band/Doc/readme.txt", "no audio", day)
	srv := httptest.NewServer(nc)
	t.Cleanup(srv.Close)
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	db.LoadDemo(t.Context(), d)
	client, err := NewClient(srv.URL+"/cloud/", "me@home", "app-pw")
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(t.TempDir(), "audio")
	f := &fixture{newSync(client, media.New(d, "", own), editor.NewStore(d)), t, nc, own}
	if err := f.SetFolder(t.Context(), "Music/Band"); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) write(name, data string, mod time.Time) {
	f.t.Helper()
	p := filepath.Join(f.own, filepath.FromSlash(name))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		f.t.Fatal(err)
	}
	os.Chtimes(p, mod, mod)
}

// run syncs and compares both sides with want: "path=content|…" below the folder.
func (f *fixture) run(want string) Status {
	f.t.Helper()
	f.once(f.t.Context())
	st, err := f.Status(f.t.Context())
	if err != nil || st.Error != nil {
		f.t.Fatalf("%v %v", err, st.Error)
	}
	f.sides(want, want)
	// Nothing is left to do.
	f.nc.log = nil
	f.once(f.t.Context())
	if again, _ := f.Status(f.t.Context()); again.Changes != 0 || len(f.nc.log) > 0 || again.Error != nil {
		f.t.Fatalf("second sync: %+v %v", again, f.nc.log)
	}
	return st
}

func (f *fixture) sides(app, cloud string) {
	f.t.Helper()
	files, err := f.lib.OwnFiles()
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, x := range files {
		data, _ := os.ReadFile(filepath.Join(f.own, filepath.FromSlash(x.Path)))
		out = append(out, x.Path+"="+string(data))
	}
	slices.Sort(out)
	if got := strings.Join(out, "|"); got != app {
		f.t.Errorf("app:   %s\nwant:  %s", got, app)
	}
	got := strings.ReplaceAll(strings.ReplaceAll(f.nc.list(), "Music/Band/Doc/readme.txt=no audio", ""), "Music/Band/", "")
	if got = strings.Trim(strings.ReplaceAll(got, "||", "|"), "|"); got != cloud {
		f.t.Errorf("cloud: %s\nwant:  %s", got, cloud)
	}
}

func (f *fixture) assign(song int64, name string) {
	f.t.Helper()
	if err := f.store.AddRecordings(f.t.Context(), []editor.NewRecording{{ArrangementID: song, Path: "app:/" + name, Kind: "original"}}, "test"); err != nil {
		f.t.Fatal(err)
	}
	f.lib.Scan(f.t.Context())
}

// recordings of a song as "path" or "path (missing)".
func (f *fixture) recordings(song int64) string {
	f.t.Helper()
	list, err := f.store.ListRecordings(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, s := range list {
		for _, r := range s.Recordings {
			if s.ID == song {
				if !r.Linked {
					r.Path += " (missing)"
				}
				out = append(out, r.Path)
			}
		}
	}
	return strings.Join(out, "|")
}

func TestSyncBothWays(t *testing.T) {
	f := newFixture(t)
	// First sync: brings both sides together. The same file on both sides is no conflict, whatever its time.
	f.write("here.mp3", "1", day)
	f.write("Sub/Ümlaut & 100%#?.mp3", "2", day)
	f.write("same.mp3", "3", day)
	f.write("same later.mp3", "4", day.Add(time.Hour))
	f.write("both.mp3", "app", day)
	f.nc.put("Music/Band/there/a+b.mp3", "5", day)
	f.nc.put("Music/Band/same.mp3", "3", day)
	f.nc.put("Music/Band/same later.mp3", "4", day)
	f.nc.put("Music/Band/both.mp3", "nc!", day.Add(time.Minute))
	f.nc.put("Music/Band/both 2.mp3", "x", day)
	st := f.run("Sub/Ümlaut & 100%#?.mp3=2|both (Nextcloud).mp3=nc!|both 2.mp3=x|both.mp3=app|here.mp3=1|same later.mp3=4|same.mp3=3|there/a+b.mp3=5")
	if st.Files != 8 || st.SyncAt == 0 || len(st.Problems) != 0 {
		t.Fatalf("%+v", st)
	}
	if info, err := os.Stat(filepath.Join(f.own, "there", "a+b.mp3")); err != nil || !info.ModTime().Equal(day) {
		t.Fatalf("time not kept: %v %v", info, err)
	}

	// Changed on one side, deleted on one side; a change wins over deleting.
	f.write("here.mp3", "1 app", day.Add(2*time.Hour))
	f.nc.put("Music/Band/same.mp3", "3 cloud", day.Add(2*time.Hour))
	os.Remove(filepath.Join(f.own, "both 2.mp3"))
	f.nc.remove("Music/Band/there/a+b.mp3")
	os.Remove(filepath.Join(f.own, "both (Nextcloud).mp3"))
	f.nc.put("Music/Band/both (Nextcloud).mp3", "newer", day.Add(3*time.Hour))
	f.write("same later.mp3", "newer too", day.Add(3*time.Hour))
	f.nc.remove("Music/Band/same later.mp3")
	f.run("Sub/Ümlaut & 100%#?.mp3=2|both (Nextcloud).mp3=newer|both.mp3=app|here.mp3=1 app|same later.mp3=newer too|same.mp3=3 cloud")
}

func TestSyncKeepsSongs(t *testing.T) {
	f := newFixture(t)
	f.write("Angels.mp3", "a", day)
	f.write("Zombie.mp3", "z", day.Add(time.Second))
	f.write("Shallow.mp3", "s", day.Add(2*time.Second))
	f.run("Angels.mp3=a|Shallow.mp3=s|Zombie.mp3=z")
	f.assign(1, "Angels.mp3")
	f.assign(3, "Zombie.mp3")
	f.assign(4, "Shallow.mp3")

	// Renamed there: the song follows. Renamed here: moved there, not sent again.
	f.nc.rename("Music/Band/Angels.mp3", "Music/Band/New/Angels live.mp3")
	f.nc.files["Music/Band/New"] = &node{id: 900, dir: true}
	if _, err := f.lib.Rename("app:/Zombie.mp3", "Zombie 2"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.FileRenamed(t.Context(), "app:/Zombie.mp3", "app:/Zombie 2.mp3", "test"); err != nil {
		t.Fatal(err)
	}
	f.nc.log = nil
	f.once(t.Context())
	if got := strings.Join(f.nc.log, "|"); got != "MOVE Music/Band/Zombie.mp3" {
		t.Errorf("sent: %s", got)
	}
	f.run("New/Angels live.mp3=a|Shallow.mp3=s|Zombie 2.mp3=z")
	if got := f.recordings(1) + "|" + f.recordings(3); got != "app:/New/Angels live.mp3|app:/Zombie 2.mp3" {
		t.Errorf("recordings: %s", got)
	}
	// Deleted there: the song has it no more.
	f.nc.remove("Music/Band/Shallow.mp3")
	f.run("New/Angels live.mp3=a|Zombie 2.mp3=z")
	if got := f.recordings(4); got != "" {
		t.Errorf("deleted file: %s", got)
	}
}

func TestSyncDeletesNothingByFault(t *testing.T) {
	f := newFixture(t)
	f.write("a.mp3", "a", day)
	f.write("b.mp3", "b", day)
	const all = "a.mp3=a|b.mp3=b"
	f.run(all)
	fails := func(text string) {
		t.Helper()
		f.once(t.Context())
		if st, _ := f.Status(t.Context()); st.Error == nil || !strings.Contains(st.Error.Error(), text) || st.Running {
			t.Errorf("%q: %+v %v", text, st, st.Error)
		}
	}
	f.nc.down = true
	fails("not available")
	f.nc.down = false
	f.sides(all, all)

	f.nc.rename("Music/Band", "Music/Other")
	fails("no longer in the Nextcloud")
	f.nc.rename("Music/Other", "Music/Band")
	f.sides(all, all)

	f.nc.remove("Music/Band/a.mp3")
	f.nc.remove("Music/Band/b.mp3")
	fails("is empty")
	f.sides(all, "")
	// Chosen again, both sides are brought together.
	if err := f.SetFolder(t.Context(), "Music/Band"); err != nil {
		t.Fatal(err)
	}
	f.run(all)

	os.Remove(filepath.Join(f.own, "a.mp3"))
	os.Remove(filepath.Join(f.own, "b.mp3"))
	fails("no MP3s any more")
	f.sides("", all)
	// Without the folder there is no state of a last sync either, e.g. a new disk: everything comes back.
	os.RemoveAll(f.own)
	f.run(all)
}

func TestSetFolder(t *testing.T) {
	f := newFixture(t)
	for _, bad := range []string{"Gone", "../x", "/x", ".", "Music/Band/Doc/readme.txt"} {
		if err := f.SetFolder(t.Context(), bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	names, files, err := f.Folders(t.Context(), "Music/Band")
	if err != nil || files != 0 || !slices.Equal(names, []string{"Doc"}) {
		t.Fatalf("%v %d %v", names, files, err)
	}
	if names, _, err = f.Folders(t.Context(), "."); err != nil || !slices.Equal(names, []string{"Music"}) {
		t.Fatalf("top: %v %v", names, err)
	}
	f.lib.SetRoot(t.TempDir())
	if err := f.SetFolder(t.Context(), "Music"); err == nil {
		t.Error("a band with an MP3 folder must take over its files first")
	}
	f.client.pass = "wrong"
	if _, _, err := f.Folders(t.Context(), "."); err == nil || !strings.Contains(err.Error(), "password") {
		t.Errorf("wrong password: %v", err)
	}
}

func TestLoop(t *testing.T) {
	f := newFixture(t)
	s := NewSync(f.client, f.lib, f.store)
	if _, err := f.lib.Upload("new.mp3", strings.NewReader("n")); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); !strings.Contains(f.nc.list(), "new.mp3=n"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not uploaded")
		}
	}
	s.Close()
}

// Somebody who presses the button and then waits for the end must see what this sync did.
func TestStart(t *testing.T) {
	f := newFixture(t)
	s := NewSync(f.client, f.lib, f.store)
	defer s.Close()
	wait := func() Status {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if st, err := s.Status(t.Context()); err != nil || !st.Running {
				return st
			}
		}
		t.Fatal("does not end")
		return Status{}
	}
	s.Start()
	wait()
	f.nc.put("Music/Band/new.mp3", "n", day)
	s.Start()
	if st, _ := s.Status(t.Context()); !st.Running {
		t.Fatalf("not running: %+v", st)
	}
	if st := wait(); st.Changes != 1 || st.Files != 1 || st.Error != nil {
		t.Fatalf("%+v", st)
	}
	if err := s.SetFolder(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	s.Start()
	if st, _ := s.Status(t.Context()); st.Running {
		t.Error("running without a folder")
	}
}
