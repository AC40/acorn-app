// Package storetest makes tests with a database fast: all migrations take most
// of the time of a small test, and they give the same empty file each time.
package storetest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"acorn/internal/store"
)

// empty is the file of a new database, made once for a test program.
var empty = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "acorn-storetest")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "a.db")
	st, err := store.Open(context.Background(), path, nil)
	if err != nil {
		return nil, err
	}
	// The last connection that closes puts everything into the one file.
	if err := st.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// File puts a new, empty database at path and returns path, for store.Open. A
// file that is there stays as it is: a test opens it again as a restart does.
// The migrations themselves are tested in store.
func File(t testing.TB, path string) string {
	t.Helper()
	b, err := empty()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return path
	}
	if err == nil {
		_, err = f.Write(b)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// Dir is a folder for the data of a new server, with its empty database.
func Dir(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	File(t, filepath.Join(dir, "acorn.db"))
	return dir
}
