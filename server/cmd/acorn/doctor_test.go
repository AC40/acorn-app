package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/app"
	"acorn/internal/doctor"
	"acorn/internal/store"
)

// changeDB runs SQL on the database in dir, as it is.
func changeDB(t *testing.T, dir, sqlText string) {
	t.Helper()
	db, err := sql.Open("sqlite", app.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(sqlText); err != nil {
		t.Fatal(err)
	}
}

func newDB(t *testing.T, dir string) {
	t.Helper()
	st, err := store.Open(context.Background(), app.DBPath(dir), nil)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
}

// The server of the version before can still work with this database.
func TestDoctorChangesNoDatabase(t *testing.T) {
	dir := t.TempDir()
	changeDB(t, dir, `CREATE TABLE schema_version (version INTEGER NOT NULL); INSERT INTO schema_version VALUES (0)`)
	ch := machineCheck(t, "database", dir, "")
	st, err := store.OpenExisting(context.Background(), app.DBPath(dir), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v, err := st.SchemaVersion(context.Background()); err != nil || v != 0 {
		t.Errorf("the check brought the database to form %d (%v)", v, err)
	}
	if ch.State != doctor.Warn || !strings.Contains(ch.Hint, "estart the server") {
		t.Errorf("%+v", ch)
	}
}

func TestDoctorSeesABrokenDatabase(t *testing.T) {
	dir := t.TempDir()
	newDB(t, dir)
	if ch := machineCheck(t, "database", dir, ""); ch.State != doctor.OK {
		t.Fatalf("a good one: %+v", ch)
	}
	changeDB(t, dir, `ALTER TABLE bots RENAME TO lost`)
	if ch := machineCheck(t, "database", dir, ""); ch.State != doctor.Fail || !strings.Contains(ch.Message, "bots") {
		t.Errorf("without its bots: %+v", ch)
	}
}

func program(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// The doctor looks with the eyes of the service, not of this shell.
func TestDoctorSeesAsTheService(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root has another file")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/shell")
	t.Setenv("ACORN_SANDBOX", "")
	t.Setenv("ACORN_VOICE", "off")
	t.Setenv("OTHER", "mine")
	seeAsService()
	if os.Getenv("PATH") != "/shell" {
		t.Fatal("without a service the shell counts")
	}
	dir := filepath.Join(home, ".config", "acorn")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "env"), []byte("PATH=/service\nACORN_SANDBOX=off\nACORN_VOICE=on\nOTHER=x\n"), 0o600)
	seeAsService()
	for k, want := range map[string]string{"PATH": "/service", "ACORN_SANDBOX": "off", "ACORN_VOICE": "off", "OTHER": "mine"} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}
