package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
)

// defaultBandID is the folder and ID of the first band in a new installation.
const defaultBandID = "first-band"

// noteSuffix ends the name of the file <ID>-umgezogen.txt, which told older versions which band is the first one.
const noteSuffix = "-umgezogen.txt"

// firstBandID returns the ID of the first band. The only difference to the others is its API without prefix
// (setlists saved on devices from before there were several bands stay valid), so it must not change:
// stored is the ID kept in the user database, "" if there is none yet.
func firstBandID(stored, dataDir, bandsDir string) (string, error) {
	ids := []string{}
	for _, b := range findBands(bandsDir) {
		ids = append(ids, b.id)
	}
	id := stored
	if id == "" {
		var err error
		if id, err = idFromNote(dataDir); err != nil {
			return "", err
		}
	}
	switch {
	case slices.Contains(ids, id):
		return id, nil
	case id != "" && len(ids) > 0:
		// An empty band in its place would look like lost data.
		return "", fmt.Errorf("the database of the first band is missing: %s", filepath.Join(bandsDir, id, "setlist.sqlite"))
	case id != "":
		return id, nil
	case len(ids) == 0:
		if old := filepath.Join(dataDir, "setlist.sqlite"); isFile(old) {
			return "", fmt.Errorf("the database %s is at the place of an older version, move it to %s", old, filepath.Join(bandsDir, defaultBandID, "setlist.sqlite"))
		}
		return defaultBandID, nil
	case slices.Contains(ids, defaultBandID):
		return defaultBandID, nil
	}
	if len(ids) > 1 {
		slog.Warn("not known which band is the first one, taking the first by name", "band", ids[0])
	}
	return ids[0], nil
}

func idFromNote(dataDir string) (string, error) {
	notes, err := filepath.Glob(filepath.Join(dataDir, "*"+noteSuffix))
	if err != nil {
		return "", err
	}
	var ids []string
	for _, n := range notes {
		if id := strings.TrimSuffix(filepath.Base(n), noteSuffix); bandID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 1 {
		return "", fmt.Errorf("several files *%s in %s, keep only the one of the first band: %s", noteSuffix, dataDir, strings.Join(ids, ", "))
	}
	return strings.Join(ids, ""), nil
}

// openFirstBand opens the first band, in a new installation with an empty database, and remembers which one it is.
func openFirstBand(ctx context.Context, open func(id string) error, store interface {
	FirstBand(context.Context) (string, error)
	SetFirstBand(context.Context, string) error
}, dataDir, bandsDir string) (string, error) {
	stored, err := store.FirstBand(ctx)
	if err != nil {
		return "", err
	}
	id, err := firstBandID(stored, dataDir, bandsDir)
	if err != nil {
		return "", err
	}
	if err := open(id); err != nil {
		return "", err
	}
	if id != stored {
		return id, store.SetFirstBand(ctx, id)
	}
	return id, nil
}
