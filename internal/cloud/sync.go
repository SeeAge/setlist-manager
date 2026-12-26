package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
)

const (
	interval = 5 * time.Minute // how often changes in the Nextcloud are looked for
	settle   = 3 * time.Second // after a change in the app, so that several go in one sync
	user     = "Nextcloud"     // in the change log
)

// ErrFolder: this folder cannot be used.
var ErrFolder = errors.New("invalid folder")

// Status is the state of the sync of a band.
type Status struct {
	Folder  string `json:"folder"` // in the Nextcloud, "" = no sync
	Running bool   `json:"running"`
	// Of the last sync that went through:
	Files  int   `json:"files"`
	SyncAt int64 `json:"syncAt"` // Unix seconds, 0 = none since the start of the server
	// Changes of the running or last sync:
	Changes int `json:"changes"`
	// Problems are files the last sync had to leave out.
	Problems []Problem `json:"problems"`
	// Error: the last sync was stopped.
	Error *msg.Message `json:"error,omitempty"`
}

// Problem is a file that could not be synced.
type Problem struct {
	File  string       `json:"file"`
	Error *msg.Message `json:"error"`
}

// Sync keeps the app's own MP3s of one band in step with a folder in the Nextcloud, in both directions:
// new, changed, renamed and deleted files. The state after the last sync lies next to the files (state.go), so what
// differs from it was changed since then. When both sides were changed, both files are kept.
type Sync struct {
	client *Client
	lib    *media.Library
	store  *editor.Store
	db     *sql.DB
	kick   chan struct{}
	now    chan struct{}
	stop   context.CancelFunc
	ended  chan struct{}

	run sync.Mutex // one sync, or change of the folder, at a time

	mu     sync.Mutex
	cancel context.CancelFunc // of the running sync
	asked  bool               // somebody waits for the next sync, see Start
	status Status
}

// NewSync starts the sync of a band; without a folder it does nothing. Close ends it.
func NewSync(client *Client, lib *media.Library, store *editor.Store) *Sync {
	s := newSync(client, lib, store)
	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	go s.loop(ctx)
	lib.OnChange(s.Kick)
	s.Kick()
	return s
}

func newSync(client *Client, lib *media.Library, store *editor.Store) *Sync {
	return &Sync{client: client, lib: lib, store: store, db: store.DB(), kick: make(chan struct{}, 1), now: make(chan struct{}, 1), ended: make(chan struct{}),
		status: Status{Problems: []Problem{}}}
}

// Close stops the sync and waits for its end.
func (s *Sync) Close() {
	s.stop()
	<-s.ended
}

// Kick asks for a sync soon.
func (s *Sync) Kick() {
	select {
	case s.kick <- struct{}{}:
	default: // asked for already
	}
}

// Start asks for a sync at once. Until it is over, Status says that a sync is running.
func (s *Sync) Start() {
	s.mu.Lock()
	s.asked = true
	s.mu.Unlock()
	select {
	case s.now <- struct{}{}:
	default: // asked for already
	}
}

func (s *Sync) loop(ctx context.Context) {
	defer close(s.ended)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.now:
		case <-s.kick:
			select {
			case <-ctx.Done():
				return
			case <-s.now:
			case <-time.After(settle):
			}
		}
		s.once(ctx)
	}
}

// Status returns the state, with the folder from the database.
func (s *Sync) Status(ctx context.Context) (Status, error) {
	folder, err := s.folder(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Folder, st.Problems = folder, slices.Clone(st.Problems)
	st.Running = folder != "" && (st.Running || s.asked)
	return st, err
}

func (s *Sync) folder(ctx context.Context) (string, error) {
	var folder string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = 'cloud.folder'`).Scan(&folder)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return folder, err
}

// Folders looks into a folder of the Nextcloud, "." = all files of the account.
func (s *Sync) Folders(ctx context.Context, in string) (names []string, files int, err error) {
	if !fs.ValidPath(in) {
		return nil, 0, ErrFolder
	}
	names, files, err = s.client.folders(ctx, in)
	if errors.Is(err, errNotFound) {
		err = ErrFolder
	}
	return names, files, err
}

// SetFolder chooses the folder in the Nextcloud, "" = no sync. The first sync with a folder brings both sides
// together and deletes nothing.
func (s *Sync) SetFolder(ctx context.Context, folder string) error {
	if folder != "" {
		if s.lib.Root() != "" {
			return msg.New("this band still uses an MP3 folder; please take over its MP3s first")
		}
		if folder == "." {
			return msg.New("please choose a folder for the MP3s of this band")
		}
		if _, _, err := s.Folders(ctx, folder); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.run.Lock()
	defer s.run.Unlock()
	if err := s.lib.SaveSyncState(nil); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO app_setting (key, value) VALUES ('cloud.folder', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = datetime('now')`, folder); err != nil {
		return err
	}
	s.set(func(st *Status) { *st = Status{Problems: []Problem{}} })
	s.Kick()
	return nil
}

func (s *Sync) set(change func(st *Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.status)
}

// once does one sync and notes how it went.
func (s *Sync) once(ctx context.Context) {
	s.run.Lock()
	defer s.run.Unlock()
	folder, err := s.folder(ctx)
	if err == nil && folder == "" {
		s.mu.Lock()
		s.asked = false
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	s.cancel, s.asked = cancel, false
	s.status.Running, s.status.Changes, s.status.Problems = true, 0, []Problem{}
	s.mu.Unlock()
	files := 0
	if err == nil {
		files, err = s.sync(ctx, folder)
	}
	s.set(func(st *Status) {
		s.cancel, st.Running = nil, false
		if ctx.Err() != nil {
			return
		}
		if st.Error = nil; err != nil {
			slog.Warn("sync with the Nextcloud stopped", "folder", folder, "err", err)
			st.Error = message(err)
			return
		}
		st.Files, st.SyncAt = files, time.Now().Unix()
	})
}

func message(err error) *msg.Message {
	var off *offline
	if errors.As(err, &off) {
		err = off.error
	}
	if m := msg.From(err); m != nil {
		return m
	}
	return msg.New("this did not work: {error}", "error", err)
}

// pass is one sync.
type pass struct {
	*Sync
	ctx    context.Context
	folder string
	local  map[string]media.OwnFile
	remote map[string]remote
	base   map[string]known
}

func (s *Sync) sync(ctx context.Context, folder string) (files int, err error) {
	if s.lib.Root() != "" {
		return 0, msg.New("this band still uses an MP3 folder; please take over its MP3s first")
	}
	p := &pass{Sync: s, ctx: ctx, folder: folder, local: map[string]media.OwnFile{}}
	if p.remote, err = s.client.tree(ctx, folder); err != nil {
		if errors.Is(err, errNotFound) {
			return 0, msg.New("the folder “{folder}” is no longer in the Nextcloud; nothing was deleted, please choose it again", "folder", folder)
		}
		return 0, err
	}
	own, err := s.lib.OwnFiles()
	if err != nil {
		return 0, err
	}
	for _, f := range own {
		p.local[f.Path] = f
	}
	if p.base, err = s.loadState(folder); err != nil {
		return 0, err
	}
	// A whole side that is suddenly empty is a fault rather than a wish.
	if len(p.base) > 1 && len(p.remote) == 0 {
		return 0, msg.New("the folder “{folder}” in the Nextcloud is empty; nothing was deleted, to go on please choose the folder again", "folder", folder)
	}
	if len(p.base) > 1 && len(p.local) == 0 {
		return 0, msg.New("the app has no MP3s any more; nothing was deleted in the Nextcloud, to go on please choose the folder again")
	}
	if err := p.renames(); err != nil {
		return 0, err
	}
	paths := map[string]bool{}
	for f := range p.local {
		paths[f] = true
	}
	for f := range p.remote {
		paths[f] = true
	}
	for f := range p.base {
		paths[f] = true
	}
	order := make([]string, 0, len(paths))
	for f := range paths {
		order = append(order, f)
	}
	slices.Sort(order)
	// Deleting comes last: before it, everything that is new is safe on both sides.
	for _, deleting := range []bool{false, true} {
		for _, f := range order {
			if err := p.try(f, func() error { return p.file(f, deleting) }); err != nil {
				return 0, err
			}
		}
	}
	return len(p.base), nil
}

// try runs a step for one file. A problem with this file only is noted, anything else ends the sync.
func (p *pass) try(name string, step func() error) error {
	err := step()
	var off *offline
	switch {
	case err == nil:
		return nil
	case p.ctx.Err() != nil:
		return p.ctx.Err()
	case errors.As(err, &off):
		return err
	case errors.Is(err, errChanged), errors.Is(err, media.ErrChanged):
		return nil // somebody was quicker, the next sync sees the new state
	case errors.Is(err, media.ErrInvalid):
		err = msg.New("a file with this name cannot be stored in the app")
	}
	slog.Warn("file not synced", "file", name, "err", err)
	p.set(func(st *Status) { st.Problems = append(st.Problems, Problem{name, message(err)}) })
	return nil
}

func (p *pass) changed(what, name string) {
	slog.Info("synced with the Nextcloud", "change", what, "file", name)
	p.set(func(st *Status) { st.Changes++ })
}

// remember notes that both sides have the same file now.
func (p *pass) remember(name, version string, r remote) error {
	p.base[name] = known{Version: version, ETag: r.etag, ID: r.id}
	return p.saveState(p.folder, p.base)
}

func (p *pass) forget(name string) error {
	delete(p.base, name)
	return p.saveState(p.folder, p.base)
}

// at is the path of a file in the account.
func (p *pass) at(name string) string { return path.Join(p.folder, name) }

// renames carries over files that were renamed or moved to another subfolder on one side: the songs keep them,
// and they need not be transferred again.
func (p *pass) renames() error {
	byID, byVersion := map[string]string{}, map[string][]string{}
	for name, r := range p.remote {
		if _, ok := p.base[name]; !ok && r.id != "" {
			byID[r.id] = name
		}
	}
	for name, l := range p.local {
		if _, ok := p.base[name]; !ok {
			byVersion[l.Version] = append(byVersion[l.Version], name)
		}
	}
	names := make([]string, 0, len(p.base))
	for name := range p.base {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, from := range names {
		k := p.base[from]
		l, here := p.local[from]
		r, there := p.remote[from]
		to := byID[k.ID]
		if _, taken := p.local[to]; here && !there && to != "" && !taken {
			if err := p.try(to, func() error { return p.renamedThere(from, to, l, k) }); err != nil {
				return err
			}
			continue
		}
		candidates := byVersion[k.Version]
		if here || !there || r.etag != k.ETag || len(candidates) != 1 {
			continue
		}
		to = candidates[0]
		if _, taken := p.remote[to]; !taken {
			if err := p.try(to, func() error { return p.renamedHere(from, to, r) }); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pass) renamedThere(from, to string, l media.OwnFile, k known) error {
	if err := p.lib.MoveOwn(from, to, l.Version); err != nil {
		return err
	}
	// From here on the songs must follow, even if the sync is stopped.
	ctx := context.WithoutCancel(p.ctx)
	if err := p.store.FileRenamed(ctx, media.OwnPath(from), media.OwnPath(to), user); err != nil {
		if back := p.lib.MoveOwn(to, from, l.Version); back != nil {
			err = errors.Join(err, back)
		}
		return err
	}
	p.scan()
	delete(p.local, from)
	l.Path = to
	p.local[to] = l
	p.changed("renamed in the app", to)
	if err := p.forget(from); err != nil {
		return err
	}
	return p.remember(to, k.Version, remote{etag: k.ETag, id: k.ID}) // its content is compared below
}

func (p *pass) renamedHere(from, to string, r remote) error {
	if err := p.client.makeFolders(p.ctx, p.folder, to); err != nil {
		return err
	}
	if err := p.client.move(p.ctx, p.at(from), p.at(to), r.etag); err != nil {
		return err
	}
	now, err := p.client.stat(p.ctx, p.at(to))
	if err != nil {
		return err
	}
	delete(p.remote, from)
	p.remote[to] = now
	p.changed("renamed in the Nextcloud", to)
	if err := p.forget(from); err != nil {
		return err
	}
	return p.remember(to, p.local[to].Version, now)
}

// file brings one file in step; deleting: only deletes, otherwise everything but that.
func (p *pass) file(name string, deleting bool) error {
	l, here := p.local[name]
	r, there := p.remote[name]
	k, before := p.base[name]
	newHere, newThere := here && l.Version != k.Version, there && r.etag != k.ETag
	if deleting {
		switch {
		case !before:
			return nil
		case !here && !there:
			return p.forget(name)
		case !here && !newThere:
			return p.deleteThere(name, r)
		case !there && !newHere:
			return p.deleteHere(name, l)
		}
		return nil
	}
	switch {
	case here && there && !newHere && !newThere:
		return nil
	case here && there && newHere && newThere, here && there && !before:
		same, err := p.same(name, l, r)
		if err != nil {
			return err
		}
		if same {
			return p.remember(name, l.Version, r)
		}
		return p.keepBoth(name, l, r)
	case here && newHere:
		return p.upload(name, l, r.etag)
	case there && newThere:
		// Only moved or touched, the file is the same.
		if here && l.Size == r.size && l.Mod.Unix() == r.mod.Unix() {
			return p.remember(name, l.Version, r)
		}
		return p.download(name, name, l.Version, r)
	}
	return nil // deleted or nothing to do
}

// same reports whether both sides have the same content. The time is kept when files are copied, so
// the files need not be read if it matches.
func (p *pass) same(name string, l media.OwnFile, r remote) (bool, error) {
	if l.Size != r.size {
		return false, nil
	}
	if l.Mod.Unix() == r.mod.Unix() {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(p.ctx, fileTimeout)
	defer cancel()
	body, err := p.client.get(ctx, p.at(name), r.etag)
	if err != nil {
		return false, err
	}
	defer body.Close()
	return p.lib.SameAsOwn(name, body)
}

func (p *pass) upload(name string, l media.OwnFile, etag string) error {
	f, err := p.lib.OpenOwn(name)
	if err != nil {
		return err
	}
	defer f.Close()
	if etag == "" {
		if err := p.client.makeFolders(p.ctx, p.folder, name); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(p.ctx, fileTimeout)
	defer cancel()
	if err := p.client.put(ctx, p.at(name), f, l.Size, l.Mod, etag); err != nil {
		return err
	}
	r, err := p.client.stat(p.ctx, p.at(name))
	if err != nil {
		return err
	}
	p.remote[name] = r
	p.changed("uploaded", name)
	return p.remember(name, l.Version, r)
}

// download stores the file name of the Nextcloud as to; version is the one it replaces.
func (p *pass) download(name, to, version string, r remote) error {
	ctx, cancel := context.WithTimeout(p.ctx, fileTimeout)
	defer cancel()
	body, err := p.client.get(ctx, p.at(name), r.etag)
	if err != nil {
		return err
	}
	defer body.Close()
	now, err := p.lib.StoreOwn(to, body, r.size, r.mod, version)
	if err != nil {
		return err
	}
	p.scan()
	p.local[to] = media.OwnFile{Path: to, Version: now, Size: r.size, Mod: r.mod}
	p.changed("downloaded", to)
	if to != name {
		return nil
	}
	return p.remember(name, now, r)
}

// keepBoth: the version of the app keeps the name and its songs, the one of the Nextcloud gets a new name.
func (p *pass) keepBoth(name string, l media.OwnFile, r remote) error {
	ext := path.Ext(name)
	other := ""
	for n := 1; ; n++ {
		mark := " (Nextcloud)"
		if n > 1 {
			mark = " (Nextcloud " + strconv.Itoa(n) + ")"
		}
		other = strings.TrimSuffix(name, ext) + mark + ext
		_, here := p.local[other]
		_, there := p.remote[other]
		if !here && !there {
			break
		}
	}
	if err := p.download(name, other, "", r); err != nil {
		return err
	}
	if err := p.upload(name, l, r.etag); err != nil {
		return err
	}
	return p.upload(other, p.local[other], "")
}

func (p *pass) deleteThere(name string, r remote) error {
	if err := p.client.remove(p.ctx, p.at(name), r.etag); err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	p.changed("deleted in the Nextcloud", name)
	return p.forget(name)
}

func (p *pass) deleteHere(name string, l media.OwnFile) error {
	if err := p.lib.RemoveOwn(name, l.Version); err != nil {
		return err
	}
	if err := p.store.FileDeleted(context.WithoutCancel(p.ctx), media.OwnPath(name), user); err != nil {
		return fmt.Errorf("songs of the deleted file: %w", err)
	}
	p.changed("deleted in the app", name)
	return p.forget(name)
}

// scan links the songs with the files as they are now.
func (p *pass) scan() {
	if _, err := p.lib.Scan(context.WithoutCancel(p.ctx)); err != nil {
		slog.Warn("scan after a sync", "err", err)
	}
}
