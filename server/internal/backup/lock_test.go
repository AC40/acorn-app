package backup

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestLockTo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "plain"), filepath.Join(dir, "out", "locked")
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	gz.Write(bytes.Repeat([]byte("private words "), 20_000))
	gz.Close()
	if err := os.WriteFile(src, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, pw := range []string{"", "short"} {
		if err := LockTo(src, dst, pw); err == nil {
			t.Fatalf("the password %q was taken", pw)
		}
	}
	if err := LockTo(src, dst, "correct horse"); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if fi, _ := f.Stat(); fi.Mode().Perm() != 0o600 {
		t.Fatalf("others can read it: %v", fi.Mode())
	}
	if !IsLocked(f) {
		t.Fatal("the file is not locked")
	}
	out := filepath.Join(dir, "again")
	if err := UnlockTo(f, out, "correct horse"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, b.Bytes()) {
		t.Fatal("the content changed")
	}
	// A broken source must not leave a file that looks like a backup.
	bad := filepath.Join(dir, "bad")
	os.WriteFile(src, b.Bytes()[:b.Len()/2], 0o600)
	if err := LockTo(src, bad, "correct horse"); err == nil {
		t.Fatal("a broken backup was locked")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "bad*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".locking-*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
