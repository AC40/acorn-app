package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"acorn/internal/store"
)

func TestDatabaseGoesBack(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	path := filepath.Join(dir, "acorn.db")
	st, err := store.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	change := func(sqlText string) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(sqlText); err != nil {
			t.Fatal(err)
		}
	}
	save := func() {
		t.Helper()
		if err := saveDB(ctx, dir); err != nil {
			t.Fatal(err)
		}
	}
	back := func(want bool) {
		t.Helper()
		if got, err := putDBBack(ctx, dir); err != nil || got != want {
			t.Fatalf("put back: %v, %v; want %v", got, err, want)
		}
		if _, err := os.Stat(filepath.Join(dir, savedDB)); err == nil {
			t.Error("the copy is still there")
		}
	}

	back(false) // nothing was saved

	// The new version did not change the form: what it wrote stays.
	save()
	change(`CREATE TABLE written_later (x)`)
	back(false)
	change(`INSERT INTO written_later VALUES (1)`)

	// It did: the database from before is back, and this version opens it.
	save()
	change(`UPDATE schema_version SET version = version + 1`)
	if st, err := store.Open(ctx, path, nil); err == nil {
		st.Close()
		t.Fatal("a newer database opened")
	}
	back(true)
	st, err = store.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := os.Stat(path + ".failed-update"); err != nil {
		t.Error("the changed database is gone:", err)
	}
}
