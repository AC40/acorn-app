package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// errServerRuns: a server works with this data folder.
var errServerRuns = errors.New("another Acorn already runs with this data folder")

// lockData makes this process the only one that may change a data folder as a
// whole. acorn serve holds the lock as long as it runs; the system lets it go
// when the process ends, however it ends.
func lockData(data string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(data, "server.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return f, nil
	}
	f.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, errServerRuns
	}
	return nil, fmt.Errorf("lock the data folder %s: %w", data, err)
}
