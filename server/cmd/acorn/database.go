package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"

	"acorn/internal/store"
)

// savedDB is the database as it was before an update. A new version may change
// the database when it starts, and the version from before cannot read it then.
const savedDB = "acorn.db.before-update"

// cmdDatabase is for the scripts that update Acorn, while the server stands:
// "save" keeps the database, "back" puts it back if the new version changed
// its form, "forget" removes the copy after a good update.
func cmdDatabase(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: acorn database save|back|forget [--data <folder>]")
	}
	fs := flag.NewFlagSet("database", flag.ExitOnError)
	var c common
	c.register(fs)
	fs.Parse(args[1:])
	if err := c.resolve(); err != nil {
		return err
	}
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	ctx := context.Background()
	switch args[0] {
	case "save":
		return saveDB(ctx, c.data)
	case "back":
		done, err := putDBBack(ctx, c.data)
		if done {
			fmt.Println("The database from before the update is back.")
		}
		return err
	case "forget":
		return removeDB(filepath.Join(c.data, savedDB))
	}
	return fmt.Errorf("unknown: %s", args[0])
}

func saveDB(ctx context.Context, data string) error {
	from, to := filepath.Join(data, "acorn.db"), filepath.Join(data, savedDB)
	if _, err := os.Stat(from); errors.Is(err, iofs.ErrNotExist) {
		return nil
	}
	if err := removeDB(to); err != nil {
		return err
	}
	if err := store.Snapshot(ctx, from, to); err != nil {
		_ = removeDB(to)
		return err
	}
	return nil
}

// putDBBack reports whether it changed something. When the new version left
// the form as it was, the database stays: it may hold newer messages.
func putDBBack(ctx context.Context, data string) (bool, error) {
	now, saved := filepath.Join(data, "acorn.db"), filepath.Join(data, savedDB)
	if _, err := os.Stat(saved); errors.Is(err, iofs.ErrNotExist) {
		return false, nil
	}
	_, old, err := store.CountFile(ctx, saved)
	if err != nil {
		return false, fmt.Errorf("the saved database cannot be read: %w", err)
	}
	if _, v, err := store.CountFile(ctx, now); err == nil && v == old {
		return false, removeDB(saved)
	}
	// What the new version made stays beside it, for whoever looks for the reason.
	aside := now + ".failed-update"
	if err := removeDB(aside); err != nil {
		return false, err
	}
	for _, end := range []string{"-wal", "-shm", ""} {
		if err := os.Rename(now+end, aside+end); err != nil && !errors.Is(err, iofs.ErrNotExist) {
			return false, err
		}
	}
	if err := os.Rename(saved, now); err != nil {
		return false, err
	}
	return true, nil
}

func removeDB(path string) error {
	for _, end := range []string{"-wal", "-shm", ""} {
		if err := os.Remove(path + end); err != nil && !errors.Is(err, iofs.ErrNotExist) {
			return err
		}
	}
	return nil
}
