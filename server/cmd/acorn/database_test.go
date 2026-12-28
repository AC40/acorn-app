package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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
		if err := saveDB(ctx, ownerOf(t, dir)); err != nil {
			t.Fatal(err)
		}
	}
	back := func(want bool) {
		t.Helper()
		if got, err := putDBBack(ctx, ownerOf(t, dir)); err != nil || got != want {
			t.Fatalf("put back: %v, %v; want %v", got, err, want)
		}
		if _, err := os.Stat(filepath.Join(dir, savedDB)); err == nil {
			t.Error("the copy is still there")
		}
	}

	back(false)

	save()
	change(`CREATE TABLE written_later (x)`)
	back(false)
	change(`INSERT INTO written_later VALUES (1)`)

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

func TestDatabaseWaitsForAServerThatStops(t *testing.T) {
	dir := t.TempDir()
	newDB(t, dir)
	server, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { server.Close() })
	if err := cmdDatabase([]string{"save", "--data", dir}); err != nil {
		t.Fatalf("an update stops the server and saves at once: %v", err)
	}
}

func TestDatabaseIsNotSavedOrPutBackBesideAServer(t *testing.T) {
	usual := serverMayTakeToStop
	serverMayTakeToStop = 0
	defer func() { serverMayTakeToStop = usual }()
	dir := t.TempDir()
	newDB(t, dir)
	server, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	command := func(what string) error { return cmdDatabase([]string{what, "--data", dir}) }
	for _, what := range []string{"save", "back"} {
		if err := command(what); !errors.Is(err, errServerRuns) {
			t.Errorf("%s beside a server: %v", what, err)
		}
	}
	server.Close()
	if err := command("save"); err != nil {
		t.Fatal(err)
	}
	server, err = lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := command("forget"); err != nil {
		t.Errorf("a good update forgets the copy while the new server runs: %v", err)
	}
}
