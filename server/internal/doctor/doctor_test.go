package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestChecksRunTogetherAndNeverHang(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		slow := func(id string, d time.Duration) Probe {
			return Probe{id, id, func(context.Context) Check { time.Sleep(d); return Check{State: OK} }}
		}
		got := Run(t.Context(), []Probe{slow("a", 5*time.Second), slow("stuck", time.Hour), slow("b", 6*time.Second)})
		if d := time.Since(start); d != timeout {
			t.Fatalf("it took %v", d)
		}
		if got[0].ID != "a" || got[0].State != OK || got[1].State != Warn || got[1].Name != "stuck" || got[2].State != OK {
			t.Fatalf("%+v", got)
		}
		time.Sleep(time.Hour) // the stuck one ends
	})
}

func TestAKeyThatOthersCanReadIsMended(t *testing.T) {
	file := filepath.Join(t.TempDir(), "it's a key")
	if err := os.WriteFile(file, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(file, 0o644)
	s := &Service{Probes: []Probe{MasterKey(file, func() error { return nil }), DataDir(filepath.Join(t.TempDir(), "gone"))}}
	c := s.Run(t.Context())
	if c[0].State != Warn || !c[0].CanFix || c[0].Command != `chmod 600 '`+filepath.Dir(file)+`/it'\''s a key'` {
		t.Fatalf("%+v", c[0])
	}
	if err := s.Fix(t.Context(), "key"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if c = s.Run(t.Context()); c[0].State != OK || c[0].CanFix {
		t.Fatalf("after: %+v", c[0])
	}
	// The user must do these.
	for _, id := range []string{"data", "nothing"} {
		if err := s.Fix(t.Context(), id); !errors.Is(err, ErrCannotFix) {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func TestADataFolderThatCannotBeUsed(t *testing.T) {
	dir := t.TempDir()
	if c := DataDir(dir).Run(t.Context()); c.State != OK {
		t.Fatalf("%+v", c)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	file := filepath.Join(dir, "f")
	_ = os.WriteFile(file, nil, 0o600)
	if c := DataDir(file).Run(t.Context()); c.State != Fail {
		t.Fatalf("%+v", c)
	}
}

func TestAnOldNodeIsNotEnough(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, c := range []struct{ version, state State }{{"v20.11.1", Fail}, {"v24.1.0", OK}} {
		if err := os.WriteFile(filepath.Join(dir, "node"), []byte("#!/bin/sh\necho "+c.version+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := Node().Run(t.Context()); got.State != c.state || (got.Hint == "") != (c.state == OK) {
			t.Errorf("%s: %+v", c.version, got)
		}
	}
}
