package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/SeeAge/setlist-manager/internal/db"
)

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

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}
