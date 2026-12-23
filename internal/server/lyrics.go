package server

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SeeAge/setlist-manager/internal/docx"
	"github.com/SeeAge/setlist-manager/internal/lyrics"
	"github.com/SeeAge/setlist-manager/internal/setlist"
)

// Lyrics serves the lyrics for the stage view by title ("Titel, Interpret"): from the database
// (edited in the app) if there, otherwise from the DOCX file of that name, converted to the same
// format. DOCX results are cached until the file changes.
type Lyrics struct {
	dir   string
	texts *lyrics.Store // nil without database
	mu    sync.Mutex
	cache map[string]cachedLyrics
}

type cachedLyrics struct {
	modTime time.Time
	html    string
}

// NewLyrics serves lyrics from the database texts (may be nil) and the DOCX files in dir.
func NewLyrics(dir string, texts *lyrics.Store) *Lyrics {
	return &Lyrics{dir: dir, texts: texts, cache: map[string]cachedLyrics{}}
}

// Dir is the folder with the DOCX files.
func (l *Lyrics) Dir() string { return l.dir }

func (l *Lyrics) path(name string) (string, bool) {
	if !setlist.ValidFileName(name) {
		return "", false
	}
	p := filepath.Join(l.dir, name+".docx")
	st, err := os.Stat(p)
	return p, err == nil && st.Mode().IsRegular()
}

// Missing returns the lyrics of the setlist that do not exist.
func (l *Lyrics) Missing(ctx context.Context, sl setlist.Setlist) []string {
	return l.missingFiles(ctx, sl.LyricsFiles())
}

func (l *Lyrics) missingFiles(ctx context.Context, files []string) []string {
	missing := []string{}
	titles := map[string]bool{}
	if l.texts != nil {
		if t, err := l.texts.Titles(ctx); err == nil {
			titles = t
		}
	}
	for _, f := range files {
		if titles[strings.ToLower(strings.TrimSpace(f))] {
			continue
		}
		if _, ok := l.path(f); !ok {
			missing = append(missing, f)
		}
	}
	return missing
}

// HTML returns the converted lyrics, or ok=false if the file does not exist or cannot be read.
func (l *Lyrics) HTML(ctx context.Context, name string) (string, bool) {
	if l.texts != nil {
		if t, err := l.texts.ByTitle(ctx, name); err == nil {
			return t.HTML, true
		}
	}
	p, ok := l.path(name)
	if !ok {
		return "", false
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", false
	}
	l.mu.Lock()
	c, hit := l.cache[p]
	l.mu.Unlock()
	if hit && c.modTime.Equal(st.ModTime()) {
		return c.html, true
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	html, err := docx.ConvertBytes(data)
	if err != nil {
		slog.Warn("could not convert lyrics", "file", p, "err", err)
		return "", false
	}
	l.mu.Lock()
	l.cache[p] = cachedLyrics{modTime: st.ModTime(), html: html}
	l.mu.Unlock()
	return html, true
}
