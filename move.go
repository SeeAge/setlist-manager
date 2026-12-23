package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
)

// movedSuffix ends the name of the note <ID of the first band>-umgezogen.txt ("moved"), which lies in the
// data folder once the first band is in its band folder. It tells an old database that was never moved
// from one that an older version created after the move, and which band is the first one.
const movedSuffix = "-umgezogen.txt"

// oldPlace is where the first band lay before it got a folder like every other band.
type oldPlace struct {
	db, setlists string
}

// moveFirstBand brings the first band into dir (<bands>/<ID>) and returns where its database
// and setlists are to be opened. Whatever cannot be moved stays in use at the old place and is
// tried again at the next start, so the app never starts with an empty database instead of the real one.
func moveFirstBand(ctx context.Context, old oldPlace, dir, dataDir string) (dbFile, setlists string, err error) {
	dbFile, setlists = filepath.Join(dir, "setlist.sqlite"), filepath.Join(dir, "setlists")
	hasOld, err := exists(old.db)
	if err != nil {
		return "", "", err
	}
	hasNew, err := exists(dbFile)
	if err != nil {
		return "", "", err
	}
	note := filepath.Join(dataDir, filepath.Base(dir)+movedSuffix)
	moved, err := exists(note)
	if err != nil {
		return "", "", err
	}
	switch {
	case hasOld && hasNew && moved:
		slog.Warn("old database is not used any more, the band has its own folder", "old", old.db, "db", dbFile)
	case hasOld:
		if err := moveDatabase(ctx, old.db, dir, dataDir); err != nil {
			slog.Error("database could not be moved, staying at the old place until the next start", "from", old.db, "to", dbFile, "err", err)
			return old.db, old.setlists, nil
		}
		slog.Info("database moved", "from", old.db, "to", dbFile)
	}
	if !moved {
		if err := writeNote(note, dbFile); err != nil {
			slog.Warn("note about the move not written", "file", note, "err", err)
		}
	}
	if err := moveFolder(old.setlists, setlists); err != nil {
		slog.Error("uploaded setlists could not be moved, staying at the old place until the next start", "from", old.setlists, "to", setlists, "err", err)
		setlists = old.setlists
	}
	return dbFile, setlists, nil
}

// moveDatabase moves the database file from into the folder dir. A band folder that is already there
// without the move having happened was copied from another computer; the database in use wins and
// the copy is put aside in dataDir.
func moveDatabase(ctx context.Context, from, dir, dataDir string) error {
	if err := settle(ctx, from); err != nil {
		return err
	}
	to := filepath.Join(dir, "setlist.sqlite")
	// Also a lone -wal: next to another database it would damage it.
	leftovers, err := filepath.Glob(to + "*")
	if err != nil {
		return err
	}
	if len(leftovers) > 0 {
		aside := filepath.Join(dataDir, "backup-"+filepath.Base(dir)+"-"+time.Now().Format("2006-01-02-150405"))
		if err := rename(dir, aside); err != nil {
			return err
		}
		slog.Warn("the band folder held another database, put aside", "folder", dir, "now", aside)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return rename(from, to)
}

// settle writes everything from the write-ahead log into the database file, so that the file alone
// is complete. It fails while another process has the database open.
func settle(ctx context.Context, file string) error {
	d, err := db.Connect(file)
	if err != nil {
		return err
	}
	var busy, pages, done int
	err = d.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &pages, &done)
	if err = errors.Join(err, d.Close()); err != nil {
		return err
	}
	// SQLite deletes the log when the last connection closes.
	open, err := exists(file + "-wal")
	if err != nil {
		return err
	}
	if busy != 0 || open {
		return errors.New("the database is still open in another program")
	}
	return nil
}

// moveFolder moves from to to, unless there is nothing to move.
func moveFolder(from, to string) error {
	entries, err := os.ReadDir(from)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(entries) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) { // removes an empty folder only
		return err
	}
	return rename(from, to)
}

// rename waits a moment for a server that was just stopped or a virus scanner: Windows does not
// move open files.
func rename(from, to string) error {
	var err error
	for try := 0; try < 5; try++ {
		if try > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		if err = os.Rename(from, to); err == nil {
			return nil
		}
	}
	return err
}

func writeNote(note, dbFile string) error {
	if err := os.MkdirAll(filepath.Dir(note), 0o755); err != nil {
		return err
	}
	return os.WriteFile(note, []byte(fmt.Sprintf("The database of the first band is now in %s.\r\n"+
		"Please keep this file: it tells Setlist-Manager which band is the first one and that the move is done.\r\n", dbFile)), 0o644)
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
