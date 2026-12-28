package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"
	"time"

	"acorn/internal/store"
)

const savedDB = "acorn.db.before-update"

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
	owner, err := dropToOwnerOf(c.data, false)
	if err != nil {
		return err
	}
	ctx := context.Background()
	switch args[0] {
	case "save":
		return withServerStopped(c.data, func() error { return saveDB(ctx, owner) })
	case "back":
		return withServerStopped(c.data, func() error {
			done, err := putDBBack(ctx, owner)
			if done {
				fmt.Println("The database from before the update is back.")
			}
			return err
		})
	case "forget":
		return removeDB(filepath.Join(c.data, savedDB))
	}
	return fmt.Errorf("unknown: %s", args[0])
}

var serverMayTakeToStop = 30 * time.Second

func withServerStopped(data string, change func() error) error {
	lock, err := lockData(data)
	for end := time.Now().Add(serverMayTakeToStop); errors.Is(err, errServerRuns) && time.Now().Before(end); lock, err = lockData(data) {
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	return change()
}

func saveDB(ctx context.Context, owner ownerProcess) error {
	data := owner.data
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

func putDBBack(ctx context.Context, owner ownerProcess) (bool, error) {
	data := owner.data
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
