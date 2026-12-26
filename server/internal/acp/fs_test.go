package acp

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestFSPolicySymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	shared := t.TempDir()
	_ = os.Symlink(shared, filepath.Join(root, "shared"))
	_ = os.Symlink(outside, filepath.Join(root, "escape"))
	p := NewFSPolicy(root)
	if err := p.WriteTextFile(filepath.Join(root, "shared", "a.txt"), "x"); err == nil {
		t.Error("a link called shared opens any folder")
	}
	p = NewFSPolicy(root, shared)
	if err := p.WriteTextFile(filepath.Join(root, "shared", "a.txt"), "x"); err != nil {
		t.Errorf("shared write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(shared, "a.txt")); err != nil {
		t.Error(err)
	}
	if err := p.WriteTextFile(filepath.Join(root, "escape", "b.txt"), "x"); err == nil {
		t.Error("escape via symlink allowed")
	}
	if err := p.WriteTextFile(filepath.Join(root, "..", "c.txt"), "x"); err == nil {
		t.Error("dotdot allowed")
	}
	if _, err := p.ReadTextFile("rel.txt", nil, nil); err == nil {
		t.Error("relative path allowed")
	}
}

// A link to a file that is not there yet would create that file elsewhere.
func TestFSPolicyDanglingLinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "new")
	if err := os.Symlink(target, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	p := NewFSPolicy(root)
	for _, path := range []string{filepath.Join(root, "link"), filepath.Join(root, "link", "deeper")} {
		if err := p.WriteTextFile(path, "x"); err == nil {
			t.Errorf("%s was written", path)
		}
	}
	if _, err := os.Lstat(target); err == nil {
		t.Error("a file outside the bot's folders was created")
	}
}

func TestFSPolicyReadOnlyRoots(t *testing.T) {
	work, lib := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(lib, "SKILL.md"), []byte("hi"), 0o644)
	p := NewFSPolicy(work).WithReadOnly(lib)
	if s, err := p.ReadTextFile(filepath.Join(lib, "SKILL.md"), nil, nil); err != nil || s != "hi" {
		t.Fatalf("read: %q %v", s, err)
	}
	if err := p.WriteTextFile(filepath.Join(lib, "SKILL.md"), "changed"); err == nil {
		t.Fatal("write into a read-only root was allowed")
	}
	if err := p.WriteTextFile(filepath.Join(work, "a.txt"), "ok"); err != nil {
		t.Fatal(err)
	}
}

// Text lines are counted without trust in the numbers of a model.
func TestReadTextFileRanges(t *testing.T) {
	dir := t.TempDir()
	p := NewFSPolicy(dir)
	f := filepath.Join(dir, "a.txt")
	_ = os.WriteFile(f, []byte("one\ntwo\nthree\n"), 0o644)
	n := func(i int) *int { return &i }
	for _, c := range []struct {
		line, limit *int
		want        string
	}{{nil, nil, "one\ntwo\nthree\n"}, {n(2), n(1), "two"}, {n(1), n(-5), "one\ntwo\nthree\n"}, {n(-3), n(1), "one"}, {n(99), nil, ""},
		{n(1), n(0), "one\ntwo\nthree\n"}, {n(2), n(math.MaxInt), "two\nthree"}, {n(math.MaxInt), n(math.MaxInt), ""}} {
		got, err := p.ReadTextFile(f, c.line, c.limit)
		if err != nil || strings.TrimRight(got, "\n") != strings.TrimRight(c.want, "\n") {
			t.Errorf("%v %v: %q %v, want %q", c.line, c.limit, got, err, c.want)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err == nil {
		if _, err := p.ReadTextFile(filepath.Join(dir, "pipe"), nil, nil); err == nil {
			t.Error("read a pipe")
		}
	}
}

// A part of a file over the cap can be read, more than the cap cannot.
func TestReadTextFileOverTheCap(t *testing.T) {
	dir := t.TempDir()
	p := NewFSPolicy(dir)
	f := filepath.Join(dir, "big.log")
	line := strings.Repeat("x", 1<<20-1) + "\n"
	if err := os.WriteFile(f, []byte(strings.Repeat(line, 11)+"the end\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := func(i int) *int { return &i }
	if _, err := p.ReadTextFile(f, nil, nil); err == nil {
		t.Error("the whole file was read")
	}
	if _, err := p.ReadTextFile(f, n(1), n(2000)); err == nil {
		t.Error("a limit in lines lifts the cap")
	}
	if got, err := p.ReadTextFile(f, n(12), n(1)); err != nil || got != "the end\n" {
		t.Errorf("last line: %q %v", got, err)
	}
}
