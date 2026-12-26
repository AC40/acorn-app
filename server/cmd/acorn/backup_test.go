package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"acorn/internal/app"
	"acorn/internal/backup"
	"acorn/internal/store"
)

func TestRestoreLeavesTheDataOfARunningServer(t *testing.T) {
	t.Setenv("ACORN_MASTER_KEY", "")
	ctx, dir := context.Background(), t.TempDir()
	if err := app.CreateMasterKey(dir); err != nil {
		t.Fatal(err)
	}
	newDB(t, dir)
	file, err := makeBackup(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	changeDB(t, dir, `INSERT INTO settings (key, value) VALUES ('later', '1')`)
	later := func() string {
		t.Helper()
		st, err := store.OpenExisting(ctx, app.DBPath(dir), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		v, err := st.Setting(ctx, "later")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := backup.Prepare(ctx, backup.PrepareOptions{DataDir: dir, File: file, ID: "x"}); err != nil {
		t.Fatal(err)
	}

	server, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockData(dir); !errors.Is(err, errServerRuns) {
		t.Fatalf("a second server: %v", err)
	}
	if waits, err := applyRestore(ctx, dir); err != nil || !waits || later() != "1" {
		t.Fatalf("beside a server: waits %v, %v, data %q", waits, err, later())
	}
	// Its address is never used: the lock stops it before the restore and the port.
	if err := cmdServe([]string{"--data", dir, "--addr", "none"}); !errors.Is(err, errServerRuns) || later() != "1" {
		t.Fatalf("acorn serve beside a server: %v, data %q", err, later())
	}
	server.Close()
	if waits, err := applyRestore(ctx, dir); err != nil || waits || later() != "" {
		t.Fatalf("without a server: waits %v, %v, data %q", waits, err, later())
	}
}

// The installer lets the new program make the backup when the old one is
// broken. The database must stay as the old one can read it.
func TestCommandsLeaveAnOlderDatabase(t *testing.T) {
	t.Setenv("ACORN_MASTER_KEY", "")
	ctx, dir := context.Background(), t.TempDir()
	if err := app.CreateMasterKey(dir); err != nil {
		t.Fatal(err)
	}
	newDB(t, dir)
	changeDB(t, dir, `UPDATE schema_version SET version = version - 1`)
	if st, err := openStore(ctx, dir); err == nil {
		st.Close()
		t.Error("acorn pair would work with a database of another version")
	}
	file, err := makeBackup(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{app.DBPath(dir), file} {
		var v int
		if f == file {
			m, err := backup.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			v = m.SchemaVersion
		} else if _, v, err = store.CountFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		if v != store.SchemaLatest()-1 {
			t.Errorf("%s has form %d", f, v)
		}
	}
}

func TestNothingSetUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "none")
	if _, err := openStore(context.Background(), dir); err == nil || err.Error() != notSetUp(dir).Error() {
		t.Error(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the folder was made")
	}
}

// Root may read a backup that the user of the server may not. The command
// opened it as root and goes on as the server.
func TestRestoreFromAFileOfTheCaller(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	src, data := filepath.Join(t.TempDir(), "x.acornbackup"), t.TempDir()
	if err := os.WriteFile(src, []byte("not locked"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if p, clean, err := unlocked(data, f, ""); err != nil || p != src {
		t.Fatalf("a file that can be read is used as it is: %q %v", p, err)
	} else {
		clean()
	}
	if err := os.Chmod(src, 0); err != nil {
		t.Fatal(err)
	}
	p, clean, err := unlocked(data, f, "")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "not locked" || filepath.Base(p) != filepath.Base(src) {
		t.Errorf("%s holds %q", p, b)
	}
	clean()
	if left, _ := os.ReadDir(data); len(left) != 0 {
		t.Errorf("the copy is still there: %v", left)
	}
}
