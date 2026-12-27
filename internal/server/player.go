package server

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SeeAge/setlist-manager/internal/accounts"
	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/recording"
	"github.com/SeeAge/setlist-manager/internal/richtext"
)

// Read-only part of the Subsonic API (https://opensubsonic.netlify.app) under /rest/, so that ready-made player
// apps can play the setlists, in the car with Android Auto as well. Made for and tested against the requests of Tempus.
//
//	playlist = setlist, with the recordings Practice plays; for the next gigs also one per kind of recording
//	artist   = band
//	           and the own exercises of the user (exercises.go)
//	album    = all recordings of one kind (original, karaoke …) of a band
//
// IDs: band "duo", album "duo.karaoke", playlist "duo.e12" or "duo.e12.karaoke", song "duo.100" (media_file.id). A band ID has no dot.
// The exercises have the ID "~own" in place of the band.
// Only answers in JSON (f=json) exist, not the XML of old apps.

const subsonicVersion = "1.16.1"

// Error codes of the API.
const (
	subsonicGeneric  = 0
	subsonicMissing  = 10
	subsonicLogin    = 40
	subsonicDenied   = 50
	subsonicNotFound = 70
)

type subsonicError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *subsonicError) Error() string { return e.Message }

var errSubsonicNotFound = &subsonicError{subsonicNotFound, "not found"}

// playerSong is a "Child" of the API: a recording, or an album in a folder listing.
type playerSong struct {
	ID          string `json:"id"`
	Parent      string `json:"parent,omitempty"`
	IsDir       bool   `json:"isDir"`
	Title       string `json:"title"`
	Album       string `json:"album,omitempty"`
	AlbumID     string `json:"albumId,omitempty"`
	Artist      string `json:"artist,omitempty"`
	ArtistID    string `json:"artistId,omitempty"`
	AlbumArtist string `json:"displayAlbumArtist,omitempty"`
	Track       int    `json:"track,omitempty"`
	Size        int64  `json:"size,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Suffix      string `json:"suffix,omitempty"`
	Duration    int    `json:"duration,omitempty"`
	Path        string `json:"path,omitempty"`
	Type        string `json:"type,omitempty"`
}

type playerAlbum struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Artist    string       `json:"artist"`
	ArtistID  string       `json:"artistId"`
	SongCount int          `json:"songCount"`
	Duration  int          `json:"duration"`
	Created   string       `json:"created"`
	Songs     []playerSong `json:"song,omitempty"`
}

type playerPlaylist struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Owner     string       `json:"owner"`
	Public    bool         `json:"public"`
	SongCount int          `json:"songCount"`
	Duration  int          `json:"duration"`
	Created   string       `json:"created"`
	Changed   string       `json:"changed"`
	Songs     []playerSong `json:"entry,omitempty"`
}

type playerArtist struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	AlbumCount int           `json:"albumCount"`
	Albums     []playerAlbum `json:"album,omitempty"`
}

// kindNames name the albums. The server does not know the language of the app.
var kindNames = map[string]string{
	recording.Original: "Original", recording.Transposed: "Transposed", recording.Live: "Rehearsal/gig",
	recording.Karaoke: "Karaoke", recording.Voice: "Second voice",
}

// player answers one request.
type player struct {
	ctx context.Context
	reg *registry
	own *exercises // nil = not offered
	id  Identity
	q   url.Values
}

func registerPlayer(mux *http.ServeMux, cfg Config, reg *registry, own *exercises) {
	mux.HandleFunc("/rest/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		method := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view")
		if method == "getOpenSubsonicExtensions" { // asked before signing in
			writeSubsonic(w, map[string]any{"openSubsonicExtensions": []any{}}, nil)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := r.ParseForm(); err != nil {
			writeSubsonic(w, nil, &subsonicError{subsonicGeneric, "invalid request"})
			return
		}
		id := identityOf(r)
		if cfg.RequireLogin {
			var err error
			if id, err = playerIdentity(r.Context(), cfg.Accounts, r.Form); err != nil {
				writeSubsonic(w, nil, err)
				return
			}
		}
		if method == "stream" || method == "download" {
			if !streamRecording(w, withIdentity(r, id), reg, own) {
				writeSubsonic(w, nil, errSubsonicNotFound)
			}
			return
		}
		answer, err := (&player{r.Context(), reg, own, id, r.Form}).answer(method)
		writeSubsonic(w, answer, err)
	})
}

// playerIdentity signs in with the password for player apps. Unlike the login of the app this has no limit on
// wrong attempts: the password is random and long, and an app with an old one keeps on trying.
func playerIdentity(ctx context.Context, store *accounts.Store, q url.Values) (Identity, error) {
	password := q.Get("p")
	if enc, ok := strings.CutPrefix(password, "enc:"); ok {
		if raw, err := hex.DecodeString(enc); err == nil {
			password = string(raw)
		}
	}
	if q.Get("u") == "" || password == "" && q.Get("t") == "" {
		return Identity{}, &subsonicError{subsonicMissing, "username or password missing"}
	}
	u, err := store.PlayerLogin(ctx, q.Get("u"), password, q.Get("t"), q.Get("s"))
	if errors.Is(err, accounts.ErrLogin) {
		return Identity{}, &subsonicError{subsonicLogin, "Wrong username or password. Player apps need their own password, see My account in Setlist-Manager."}
	}
	if err != nil {
		return Identity{}, err
	}
	return identityFor(u), nil
}

// writeSubsonic answers as the API wants it: errors have status 200, too.
func writeSubsonic(w http.ResponseWriter, answer map[string]any, err error) {
	body := map[string]any{"status": "ok", "version": subsonicVersion, "type": "setlist-manager", "serverVersion": "1", "openSubsonic": true}
	if err == nil {
		for k, v := range answer {
			body[k] = v
		}
	} else {
		var known *subsonicError
		if !errors.As(err, &known) {
			slog.Error("request of a player app failed", "err", err)
			known = &subsonicError{subsonicGeneric, "internal error"}
		}
		body["status"], body["error"] = "failed", known
	}
	writeJSON(w, http.StatusOK, map[string]any{"subsonic-response": body})
}

// streamRecording passes the request on to the band, which checks the rights and serves the file (/api/media/<id>).
func streamRecording(w http.ResponseWriter, r *http.Request, reg *registry, own *exercises) bool {
	bandID, id, ok := cutID(r.Form.Get("id"))
	n, err := strconv.ParseInt(id, 10, 64)
	if !ok || err != nil {
		return false
	}
	if bandID == ownID {
		return own != nil && own.serveFile(w, r, n) == nil
	}
	band, done, ok := reg.use(bandID)
	if !ok || !identityOf(r).CanOpen(bandID) {
		if ok {
			done()
		}
		return false
	}
	defer done()
	r2 := r.Clone(r.Context())
	r2.Method = http.MethodGet
	if r.Method == http.MethodHead {
		r2.Method = http.MethodHead
	}
	r2.URL = &url.URL{Path: band.base + "/api/media/" + id}
	r2.RequestURI = r2.URL.Path
	band.handler.ServeHTTP(w, r2)
	return true
}

// cutID splits "duo.100" into band and the rest; ok is false if there is no rest.
func cutID(id string) (band, rest string, ok bool) {
	band, rest, ok = strings.Cut(id, ".")
	return band, rest, ok && rest != ""
}

func (p *player) answer(method string) (map[string]any, error) {
	switch method {
	case "ping",
		// Notes of the apps about what was played. The app does not keep them, but an error would show up as a problem.
		"scrobble", "reportPlayback", "savePlayQueue", "getPlayQueue":
		return nil, nil
	case "getLicense":
		return map[string]any{"license": map[string]any{"valid": true}}, nil
	case "getUser":
		return map[string]any{"user": map[string]any{"username": p.id.User, "streamRole": true, "downloadRole": true, "folder": []int{0}}}, nil
	case "getScanStatus":
		return map[string]any{"scanStatus": map[string]any{"scanning": false}}, nil
	case "getMusicFolders":
		return map[string]any{"musicFolders": map[string]any{"musicFolder": []any{map[string]any{"id": 0, "name": "Setlist-Manager"}}}}, nil

	case "getPlaylists":
		list, err := p.playlists()
		return map[string]any{"playlists": map[string]any{"playlist": list}}, err
	case "getPlaylist":
		list, err := p.playlist(p.q.Get("id"))
		return map[string]any{"playlist": list}, err

	case "getArtists", "getIndexes":
		artists, err := p.artists()
		index := []any{}
		for _, a := range artists {
			index = append(index, map[string]any{"name": strings.ToUpper(string([]rune(a.Name + "#")[0])), "artist": []playerArtist{{ID: a.ID, Name: a.Name, AlbumCount: a.AlbumCount}}})
		}
		return map[string]any{map[string]string{"getArtists": "artists", "getIndexes": "indexes"}[method]: map[string]any{"ignoredArticles": "", "index": index}}, err
	case "getArtist":
		a, err := p.artist(p.q.Get("id"))
		return map[string]any{"artist": a}, err
	case "getAlbum":
		a, err := p.album(p.q.Get("id"))
		return map[string]any{"album": a}, err
	case "getMusicDirectory":
		return p.directory(p.q.Get("id"))
	case "getAlbumList", "getAlbumList2":
		albums, err := p.albumList()
		return map[string]any{"albumList" + strings.TrimPrefix(method, "getAlbumList"): map[string]any{"album": albums}}, err

	case "getSong":
		song, err := p.song(p.q.Get("id"))
		return map[string]any{"song": song}, err
	case "getRandomSongs":
		songs, err := p.songs()
		rand.Shuffle(len(songs), func(i, j int) { songs[i], songs[j] = songs[j], songs[i] })
		return map[string]any{"randomSongs": map[string]any{"song": page(p.q, songs, "size", 10, "")}}, err
	case "search2", "search3":
		return p.search(method)

	case "getLyrics":
		// Asked by name, not by ID. Apps show this text as it is, unlike that of getLyricsBySongId.
		title, artist := p.q.Get("title"), p.q.Get("artist")
		text, err := p.lyrics(title, artist)
		return map[string]any{"lyrics": map[string]any{"title": title, "artist": artist, "value": text}}, err

	case "getGenres":
		return map[string]any{"genres": map[string]any{"genre": []any{}}}, nil
	case "getStarred", "getStarred2":
		return map[string]any{strings.ToLower(method[3:4]) + method[4:]: map[string]any{}}, nil

	case "createPlaylist", "updatePlaylist", "deletePlaylist", "star", "unstar", "setRating":
		return nil, &subsonicError{subsonicDenied, "Setlists can only be changed in Setlist-Manager."}
	case "getCoverArt":
		return nil, errSubsonicNotFound
	}
	return nil, &subsonicError{subsonicGeneric, "not supported by Setlist-Manager"}
}

// bands calls fn for every band the user may open.
func (p *player) bands(fn func(b *openBand, several bool) error) error {
	var ids []string
	for _, b := range p.reg.infos() {
		if p.id.CanOpen(b.ID) {
			ids = append(ids, b.ID)
		}
	}
	for _, id := range ids {
		if err := p.band(id, func(b *openBand) error { return fn(b, len(ids) > 1) }); err != nil && err != errSubsonicNotFound {
			return err
		}
	}
	return nil
}

// band calls fn with one band; errSubsonicNotFound if there is none, or the user may not open it, or it has no recordings.
func (p *player) band(id string, fn func(b *openBand) error) error {
	b, done, ok := p.reg.use(id)
	if !ok {
		return errSubsonicNotFound
	}
	defer done()
	if !p.id.CanOpen(id) || b.Editor == nil || b.Media == nil {
		return errSubsonicNotFound
	}
	return fn(b)
}

// ---------------------------------------------------------------- setlists

// may tells which setlists of the band the user sees: a substitute only their own ones.
func (p *player) may(b *openBand) (func(id int64) bool, error) {
	if p.id.person == 0 {
		return func(int64) bool { return true }, nil
	}
	ids, err := b.Editor.SubstituteSetlists(p.ctx, p.id.person)
	return func(id int64) bool { return ids[id] }, err
}

// playlists are the setlists with at least one recording, newest gig first. The gigs still to come and the latest
// one are followed by their other recordings, one playlist per kind; for all setlists that would be too long a list.
func (p *player) playlists() ([]playerPlaylist, error) {
	out := []playerPlaylist{}
	own, err := p.exercises()
	if err != nil {
		return nil, err
	}
	if own.SongCount > 0 {
		own.Songs = nil
		out = append(out, own)
	}
	err = p.bands(func(b *openBand, _ bool) error {
		may, err := p.may(b)
		if err != nil {
			return err
		}
		list, err := b.Editor.List(p.ctx)
		if err != nil {
			return err
		}
		rep, err := editor.LoadRepertoire(p.ctx, b.Editor.DB())
		if err != nil {
			return err
		}
		today, latest := time.Now().Format(time.DateOnly), true
		for _, s := range list {
			if !may(s.ID) {
				continue
			}
			sl, err := b.Editor.Get(p.ctx, s.ID)
			if errors.Is(err, editor.ErrNotFound) {
				continue // deleted a moment ago
			}
			if err != nil {
				return err
			}
			kinds := []string{""}
			if latest || s.Date >= today {
				kinds = append(kinds, recording.Kinds...)
			}
			latest = false
			for _, kind := range kinds {
				x, more := p.fromSetlist(b, sl, rep, kind)
				if x.SongCount == 0 || kind != "" && !more {
					continue
				}
				x.Songs = nil
				out = append(out, x)
			}
		}
		return nil
	})
	return out, err
}

func (p *player) playlist(id string) (out playerPlaylist, err error) {
	bandID, rest, _ := cutID(id)
	if id == ownID+"."+ownListID {
		if out, err = p.exercises(); err == nil && out.SongCount == 0 {
			err = errSubsonicNotFound
		}
		return out, err
	}
	setlistID, kind, ofKind := strings.Cut(rest, ".")
	n, ok := parseStageID(setlistID)
	if !ok || ofKind && !recording.Valid(kind) {
		return out, errSubsonicNotFound
	}
	err = p.band(bandID, func(b *openBand) error {
		may, err := p.may(b)
		if err != nil {
			return err
		}
		if !may(n) {
			return errSubsonicNotFound
		}
		sl, err := b.Editor.Get(p.ctx, n)
		if errors.Is(err, editor.ErrNotFound) {
			return errSubsonicNotFound
		}
		if err != nil {
			return err
		}
		rep, err := editor.LoadRepertoire(p.ctx, b.Editor.DB())
		if err != nil {
			return err
		}
		out, _ = p.fromSetlist(b, sl, rep, kind)
		return nil
	})
	return out, err
}

// fromSetlist lists what Practice plays: every song with the recording at the pitch of its singers, else the default one, in setlist order, reserve included.
// With a kind it lists all recordings of that kind instead; more tells whether there are others than those.
func (p *player) fromSetlist(b *openBand, sl *editor.Setlist, rep *editor.Repertoire, kind string) (out playerPlaylist, more bool) {
	arr := make(map[int64]*editor.Arrangement, len(rep.Arrangements))
	for i := range rep.Arrangements {
		arr[rep.Arrangements[i].ID] = &rep.Arrangements[i]
	}
	changed := subsonicTime(sl.UpdatedAt)
	out = playerPlaylist{ID: b.ID + "." + stagePrefix + strconv.FormatInt(sl.ID, 10), Name: sl.Name, Owner: p.id.User, Created: changed, Changed: changed, Songs: []playerSong{}}
	if kind != "" {
		out.ID += "." + kind
		out.Name += " – " + kindNames[kind]
	}
	name := p.reg.name(b.ID)
	for _, sec := range sl.Sections {
		if sec.Kind == "excluded" {
			continue
		}
		for _, e := range sec.Entries {
			a := arr[e.ArrangementID]
			if a == nil {
				continue
			}
			played := sl.PlayedRecording(a, e)
			for _, r := range a.Recordings {
				plays := r.MediaID == played || played == 0 && r.Default
				if !r.Linked || kind == "" && !plays || kind != "" && r.Kind != kind {
					continue
				}
				more = more || !plays
				s := songOf(b.ID, name, a.Title, a.Artist, a.DurationSec, r)
				s.Track = len(out.Songs) + 1
				out.Songs = append(out.Songs, s)
				out.Duration += s.Duration
			}
		}
	}
	out.SongCount = len(out.Songs)
	return out, more
}

// exercises is the playlist with the exercises of the user. They are in no album and in no search, only here.
func (p *player) exercises() (playerPlaylist, error) {
	out := playerPlaylist{ID: ownID + "." + ownListID, Owner: p.id.User, Created: subsonicTime(""), Changed: subsonicTime(""), Songs: []playerSong{}}
	if p.own == nil {
		return out, nil
	}
	name, list, err := p.own.list(p.ctx, p.id)
	out.Name = name
	for i, e := range list {
		out.Songs = append(out.Songs, playerSong{ID: ownID + "." + strconv.FormatInt(e.ID, 10), Title: e.Title, Album: name, Track: i + 1,
			Size: e.Size, ContentType: media.AudioExt[e.Ext], Suffix: strings.TrimPrefix(e.Ext, "."), Path: name + "/" + e.Title + e.Ext, Type: "music"})
	}
	out.SongCount = len(out.Songs)
	return out, err
}

func subsonicTime(updated string) string {
	t, _ := time.Parse("2006-01-02 15:04:05", updated)
	return t.Format(time.RFC3339)
}

// ---------------------------------------------------------------- recordings

// titleOf: other recordings than the default one carry their label ("-1HT") in the title.
func titleOf(title string, r editor.Recording) string {
	if r.Label != "" && !r.Default {
		title += " (" + r.Label + ")"
	}
	return title
}

// songOf describes a recording.
func songOf(bandID, bandName, title, artist string, duration int, r editor.Recording) playerSong {
	ext := strings.ToLower(path.Ext(r.Path))
	album := bandID + "." + r.Kind
	return playerSong{
		ID: bandID + "." + strconv.FormatInt(r.MediaID, 10), Parent: album, Title: titleOf(title, r), Album: kindNames[r.Kind], AlbumID: album,
		Artist: artist, ArtistID: bandID, AlbumArtist: bandName, Size: r.Size, ContentType: media.AudioExt[ext], Suffix: strings.TrimPrefix(ext, "."),
		Duration: duration, Path: bandName + "/" + kindNames[r.Kind] + "/" + path.Base(r.Path), Type: "music",
	}
}

// albumsOf returns the recordings, one album per kind; only of the songs in use, or of all.
func (p *player) albumsOf(b *openBand, all bool) ([]playerAlbum, error) {
	rep, err := editor.LoadRepertoire(p.ctx, b.Editor.DB())
	if err != nil {
		return nil, err
	}
	songs, err := b.Editor.ListRecordings(p.ctx)
	if err != nil {
		return nil, err
	}
	durations := map[int64]int{}
	for _, a := range rep.Arrangements {
		durations[a.ID] = a.DurationSec
	}
	name := p.reg.name(b.ID)
	albums := []playerAlbum{}
	for _, kind := range recording.Kinds {
		x := playerAlbum{ID: b.ID + "." + kind, Name: kindNames[kind], Artist: name, ArtistID: b.ID, Created: subsonicTime("")}
		seen := map[int64]bool{} // several versions of a song can share a file
		for _, s := range songs {
			for _, r := range s.Recordings {
				if !s.Active && !all || r.Kind != kind || !r.Linked || seen[r.MediaID] {
					continue
				}
				seen[r.MediaID] = true
				song := songOf(b.ID, name, s.Title, s.Artist, durations[s.ID], r)
				song.Track = len(x.Songs) + 1
				x.Songs = append(x.Songs, song)
				x.Duration += song.Duration
			}
		}
		if x.SongCount = len(x.Songs); x.SongCount > 0 {
			albums = append(albums, x)
		}
	}
	return albums, nil
}

// artists are the bands with their albums, songs included.
func (p *player) artists() ([]playerArtist, error) {
	out := []playerArtist{}
	err := p.bands(func(b *openBand, _ bool) error {
		albums, err := p.albumsOf(b, false)
		if len(albums) > 0 {
			out = append(out, playerArtist{ID: b.ID, Name: p.reg.name(b.ID), AlbumCount: len(albums), Albums: albums})
		}
		return err
	})
	return out, err
}

func (p *player) artist(id string) (out playerArtist, err error) {
	err = p.band(id, func(b *openBand) error {
		albums, err := p.albumsOf(b, false)
		out = playerArtist{ID: b.ID, Name: p.reg.name(b.ID), AlbumCount: len(albums), Albums: withoutSongs(albums)}
		return err
	})
	return out, err
}

func (p *player) album(id string) (out playerAlbum, err error) {
	bandID, _, _ := cutID(id)
	err = p.band(bandID, func(b *openBand) error {
		albums, err := p.albumsOf(b, false)
		if err != nil {
			return err
		}
		for _, a := range albums {
			if a.ID == id {
				out = a
				return nil
			}
		}
		return errSubsonicNotFound
	})
	return out, err
}

// albums are the albums of all bands. With several bands the name of the band is in front.
func (p *player) albums() ([]playerAlbum, error) {
	artists, err := p.artists()
	albums := []playerAlbum{}
	for _, a := range artists {
		for _, x := range a.Albums {
			if len(artists) > 1 {
				x.Name = a.Name + ": " + x.Name
			}
			albums = append(albums, x)
		}
	}
	return albums, err
}

// song finds one recording, also of a song that is no longer in use but still in a setlist.
func (p *player) song(id string) (out playerSong, err error) {
	bandID, _, _ := cutID(id)
	if bandID == ownID {
		list, err := p.exercises()
		for _, s := range list.Songs {
			if s.ID == id {
				return s, nil
			}
		}
		if err == nil {
			err = errSubsonicNotFound
		}
		return out, err
	}
	err = p.band(bandID, func(b *openBand) error {
		albums, err := p.albumsOf(b, true)
		if err != nil {
			return err
		}
		for _, a := range albums {
			for _, s := range a.Songs {
				if s.ID == id {
					out = s
					return nil
				}
			}
		}
		return errSubsonicNotFound
	})
	return out, err
}

func (p *player) songs() ([]playerSong, error) {
	albums, err := p.albums()
	songs := []playerSong{}
	for _, a := range albums {
		songs = append(songs, a.Songs...)
	}
	return songs, err
}

// lyrics finds the text of a song by title and artist as the app knows them, "" if there is none.
// Substitutes get the lyrics of the songs in their own setlists, as in the app.
func (p *player) lyrics(title, artist string) (text string, err error) {
	err = p.bands(func(b *openBand, _ bool) error {
		if text != "" {
			return nil
		}
		rep, err := editor.LoadRepertoire(p.ctx, b.Editor.DB())
		if err != nil {
			return err
		}
		for i := range rep.Arrangements {
			a := &rep.Arrangements[i]
			if a.Lyrics == "" || !strings.EqualFold(a.Artist, artist) || !hasTitle(a, title) {
				continue
			}
			if p.id.person != 0 {
				ids, err := b.Editor.SubstituteSetlists(p.ctx, p.id.person)
				if err != nil {
					return err
				}
				own, err := anySong(p.ctx, b.Editor, ids, func(x *editor.Arrangement) bool { return x.ID == a.ID })
				if err != nil {
					return err
				}
				if !own {
					continue
				}
			}
			html, ok := b.Lyrics.HTML(p.ctx, a.Lyrics)
			if !ok {
				continue
			}
			if text, err = richtext.PlainText(html); err != nil || text != "" {
				return err
			}
		}
		return nil
	})
	return text, err
}

// hasTitle reports whether title is what songOf calls the song or one of its recordings.
func hasTitle(a *editor.Arrangement, title string) bool {
	return strings.EqualFold(a.Title, title) || slices.ContainsFunc(a.Recordings, func(r editor.Recording) bool {
		return strings.EqualFold(titleOf(a.Title, r), title)
	})
}

func withoutSongs(albums []playerAlbum) []playerAlbum {
	out := slices.Clone(albums)
	for i := range out {
		out[i].Songs = nil
	}
	return out
}

func (p *player) albumList() ([]playerAlbum, error) {
	switch p.q.Get("type") {
	case "newest", "random", "alphabeticalByName", "alphabeticalByArtist":
		albums, err := p.albums()
		return page(p.q, withoutSongs(albums), "size", 10, "offset"), err
	}
	return []playerAlbum{}, nil // what was played or liked is not kept
}

// directory is the folder view: band, kind of recording, recordings.
func (p *player) directory(id string) (map[string]any, error) {
	children := []playerSong{}
	var name, parent string
	if bandID, _, ok := cutID(id); ok {
		a, err := p.album(id)
		if err != nil {
			return nil, err
		}
		name, parent, children = a.Name, bandID, a.Songs
	} else {
		a, err := p.artist(id)
		if err != nil {
			return nil, err
		}
		name = a.Name
		for _, x := range a.Albums {
			children = append(children, playerSong{ID: x.ID, Parent: id, IsDir: true, Title: x.Name, Artist: a.Name, ArtistID: id})
		}
	}
	dir := map[string]any{"id": id, "name": name, "child": children}
	if parent != "" {
		dir["parent"] = parent
	}
	return map[string]any{"directory": dir}, nil
}

// search finds songs, albums and bands with all words. An empty search finds everything, apps use that to list it.
func (p *player) search(method string) (map[string]any, error) {
	artists, err := p.artists()
	if err != nil {
		return nil, err
	}
	albums, err := p.albums()
	if err != nil {
		return nil, err
	}
	words := strings.Fields(strings.ToLower(strings.Trim(p.q.Get("query"), `"*`)))
	match := func(texts ...string) bool {
		all := strings.ToLower(strings.Join(texts, " "))
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(all, w) })
	}
	foundArtists, foundAlbums, foundSongs := []playerArtist{}, []playerAlbum{}, []playerSong{}
	for _, a := range artists {
		if match(a.Name) {
			foundArtists = append(foundArtists, playerArtist{ID: a.ID, Name: a.Name, AlbumCount: a.AlbumCount})
		}
	}
	for _, a := range albums {
		if match(a.Name) {
			foundAlbums = append(foundAlbums, a)
		}
		for _, s := range a.Songs {
			if match(s.Title, s.Artist) {
				foundSongs = append(foundSongs, s)
			}
		}
	}
	return map[string]any{"searchResult" + strings.TrimPrefix(method, "search"): map[string]any{
		"artist": page(p.q, foundArtists, "artistCount", 20, "artistOffset"),
		"album":  page(p.q, withoutSongs(foundAlbums), "albumCount", 20, "albumOffset"),
		"song":   page(p.q, foundSongs, "songCount", 20, "songOffset"),
	}}, nil
}

// page cuts the part out of list the app asked for, at most 500 as in the API.
func page[T any](q url.Values, list []T, size string, def int, offset string) []T {
	n, err := strconv.Atoi(q.Get(size))
	if err != nil {
		n = def
	}
	from, _ := strconv.Atoi(q.Get(offset))
	from = min(max(from, 0), len(list))
	return list[from:min(from+min(max(n, 0), 500), len(list))]
}

// ---------------------------------------------------------------- password for player apps

// registerPlayerPassword lets every user create and remove their password for player apps.
func registerPlayerPassword(mux *http.ServeMux, store *accounts.Store) {
	own := func(next func(w http.ResponseWriter, r *http.Request, id int64)) http.HandlerFunc {
		return signedIn(func(w http.ResponseWriter, r *http.Request) {
			id := identityOf(r).id
			if id == 0 {
				httpError(w, http.StatusBadRequest, msg.New("sign-in is switched off on this server"))
				return
			}
			next(w, r, id)
		})
	}
	mux.HandleFunc("GET /api/session/player", own(func(w http.ResponseWriter, r *http.Request, id int64) {
		since, err := store.PlayerSince(r.Context(), id)
		if err != nil {
			accountError(w, err)
			return
		}
		out := map[string]int64{"created": 0} // Unix seconds, 0 = no password
		if !since.IsZero() {
			out["created"] = since.Unix()
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /api/session/player", own(func(w http.ResponseWriter, r *http.Request, id int64) {
		password, err := store.PlayerPassword(r.Context(), id)
		if err != nil {
			accountError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"password": password})
	}))
	mux.HandleFunc("DELETE /api/session/player", own(func(w http.ResponseWriter, r *http.Request, id int64) {
		if err := store.RemovePlayer(r.Context(), id); err != nil {
			accountError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
