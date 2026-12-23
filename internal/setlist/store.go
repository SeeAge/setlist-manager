package setlist

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned for unknown setlist ids.
var ErrNotFound = errors.New("setlist not found")

// Store keeps each setlist as one JSON file in a folder.
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore creates the folder if needed.
func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// List returns all setlists, newest first.
func (s *Store) List() ([]Summary, error) {
	files, err := filepath.Glob(filepath.Join(s.dir, "*.json"))
	if err != nil {
		return nil, err
	}
	list := []Summary{}
	for _, f := range files {
		if sl, err := load(f); err == nil {
			list = append(list, sl.Summary())
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Uploaded.After(list[j].Uploaded) })
	return list, nil
}

// Get loads one setlist.
func (s *Store) Get(id string) (Setlist, error) {
	if !validID(id) {
		return Setlist{}, ErrNotFound
	}
	sl, err := load(filepath.Join(s.dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Setlist{}, ErrNotFound
	}
	return sl, err
}

// Add stores a new setlist and returns it with its id.
func (s *Store) Add(name string, entries []Entry) (Setlist, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return Setlist{}, err
	}
	sl := Setlist{
		ID:            hex.EncodeToString(buf),
		Name:          name,
		Uploaded:      time.Now().UTC().Truncate(time.Second),
		Entries:       entries,
		MissingLyrics: []string{},
	}
	data, err := json.MarshalIndent(sl, "", "  ")
	if err != nil {
		return Setlist{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp := filepath.Join(s.dir, sl.ID+".json.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return Setlist{}, err
	}
	return sl, os.Rename(tmp, filepath.Join(s.dir, sl.ID+".json"))
}

// Delete removes a setlist.
func (s *Store) Delete(id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	err := os.Remove(filepath.Join(s.dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}) < 0
}

func load(path string) (Setlist, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Setlist{}, err
	}
	var sl Setlist
	if err := json.Unmarshal(data, &sl); err != nil {
		return Setlist{}, err
	}
	if sl.Entries == nil {
		sl.Entries = []Entry{}
	}
	sl.MissingLyrics = []string{}
	return sl, nil
}
