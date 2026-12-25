package server

import (
	"context"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/SeeAge/setlist-manager/internal/editor"
	"github.com/SeeAge/setlist-manager/internal/id3"
	"github.com/SeeAge/setlist-manager/internal/media"
	"github.com/SeeAge/setlist-manager/internal/msg"
	"github.com/SeeAge/setlist-manager/internal/recording"
)

const maxTagText = 250 // characters

// fileTags are the tags of a file and those its name suggests.
type fileTags struct {
	media.FileTags
	Suggested *id3.Tags `json:"suggested,omitempty"` // nil: the name does not tell
}

// TagUploads gives new files title and artist from their name.
func TagUploads(lib *media.Library, store *editor.Store) {
	lib.TagNew(func(file string) *id3.Tags {
		n, err := tagNamer(context.Background(), lib, store)
		if err != nil {
			slog.Warn("tags for a new file", "file", file, "err", err)
			return nil
		}
		return suggested(n, file, file)
	})
}

func tagNamer(ctx context.Context, lib *media.Library, store *editor.Store) (*recording.Namer, error) {
	files, err := lib.Files()
	if err != nil {
		return nil, err
	}
	return store.TagNamer(ctx, files)
}

func suggested(n *recording.Namer, file, name string) *id3.Tags {
	title, artist, ok := n.Tags(file, name)
	if !ok {
		return nil
	}
	return &id3.Tags{Title: title, Artist: artist}
}

// registerTags: see and change title and artist in the MP3s of the app.
func registerTags(mux *http.ServeMux, lib *media.Library, store *editor.Store) {
	// All files, or with ?path= one of them, then with ?name= the suggestion for another name.
	mux.HandleFunc("GET /api/media/tags", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		n, err := tagNamer(r.Context(), lib, store)
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		if file := r.URL.Query().Get("path"); file != "" {
			t, err := lib.TagsOf(file)
			if err != nil {
				mediaError(w, err)
				return
			}
			name := file
			if to := r.URL.Query().Get("name"); to != "" {
				name = strings.ReplaceAll(to, "/", "_") + path.Ext(file)
			}
			writeJSON(w, http.StatusOK, fileTags{t, suggested(n, file, name)})
			return
		}
		files, err := lib.Tags()
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		out := make([]fileTags, len(files))
		for i, t := range files {
			out[i] = fileTags{t, suggested(n, t.Path, t.Path)}
		}
		writeJSON(w, http.StatusOK, out)
	}))

	// Several files at once. version is the one the tags were shown for. Files that cannot be changed are reported.
	mux.HandleFunc("POST /api/media/tags", requireRole(RoleRepertoire, func(w http.ResponseWriter, r *http.Request) {
		var list []struct {
			Path    string `json:"path"`
			Version string `json:"version"`
			id3.Tags
		}
		if !readJSON(w, r, &list) {
			return
		}
		type failure struct {
			Path  string       `json:"path"`
			Error *msg.Message `json:"error"`
		}
		failed := []failure{}
		for _, x := range list {
			if r.Context().Err() != nil {
				break
			}
			if err := setTags(lib, x.Path, x.Version, x.Tags); err != nil {
				failed = append(failed, failure{x.Path, asMessage(err)})
			}
		}
		lib.Scan(context.WithoutCancel(r.Context())) // the new versions of the files
		writeJSON(w, http.StatusOK, map[string]any{"failed": failed})
	}))
}

func setTags(lib *media.Library, file, version string, t id3.Tags) error {
	for _, s := range []*string{&t.Title, &t.Artist} {
		*s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(*s, ""), "\x00", ""))
		if utf8.RuneCountInString(*s) > maxTagText {
			return msg.New("title and artist may have at most {max} characters", "max", maxTagText).Of(media.ErrInvalid)
		}
	}
	return lib.SetTags(file, version, t)
}

func asMessage(err error) *msg.Message {
	if m := msg.From(err); m != nil {
		return m
	}
	return msg.New("the tags could not be changed: {error}", "error", err)
}

// renamedTags keeps the tags in step with the new name of a file, unless someone has given it others.
// before are the tags and the suggestion under the old name.
func renamedTags(ctx context.Context, lib *media.Library, store *editor.Store, before fileTags, file string) error {
	if before.Error != nil || before.Tags != (id3.Tags{}) && (before.Suggested == nil || before.Tags != *before.Suggested) {
		return nil
	}
	n, err := tagNamer(ctx, lib, store)
	if err != nil {
		return err
	}
	if t := suggested(n, file, file); t != nil {
		return lib.SetTags(file, "", *t)
	}
	return nil
}
