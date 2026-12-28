package files

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func organized(t *testing.T) (*Manager, Root) {
	t.Helper()
	m := New(t.TempDir())
	if _, err := m.EnsureHome("ada"); err != nil {
		t.Fatal(err)
	}
	r := m.BotRoot("ada")
	putFile(t, r, "/a.txt", "a")
	putFile(t, r, "/b.txt", "b")
	putFile(t, r, "/docs/a.txt", "old a")
	putFile(t, r, "/docs/deep/c.txt", "c")
	return m, r
}

func putFile(t *testing.T, r Root, p, text string) {
	t.Helper()
	if _, err := r.Write(p, strings.NewReader(text)); err != nil {
		t.Fatal(err)
	}
}

func textOf(r Root, p string) string {
	b, err := os.ReadFile(filepath.Join(r.Dir, p))
	if err != nil {
		return "-"
	}
	return string(b)
}

func hidden(t *testing.T, r Root) {
	t.Helper()
	_ = filepath.WalkDir(r.Dir, func(p string, _ fs.DirEntry, _ error) error {
		if strings.Contains(p, ".acorn-replaced") {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
}

func TestMoveAndRename(t *testing.T) {
	m, r := organized(t)
	done, err := r.MoveAll(r, []Move{{"/a.txt", "/new name.txt"}}, "")
	if err != nil || !slices.Equal(done, []Move{{"/a.txt", "/new name.txt"}}) || textOf(r, "new name.txt") != "a" || textOf(r, "a.txt") != "-" {
		t.Fatalf("rename: %v %v", done, err)
	}
	if _, err := r.MoveAll(r, []Move{{"/new name.txt", "/docs/n.txt"}, {"/docs/deep", "/deep"}}, ""); err != nil {
		t.Fatal(err)
	}
	if textOf(r, "docs/n.txt") != "a" || textOf(r, "deep/c.txt") != "c" {
		t.Fatal("several at once")
	}
	if _, err := r.MoveAll(r, []Move{{"/b.txt", "/shared/b.txt"}}, ""); err != nil || textOf(m.SharedRoot(), "b.txt") != "b" {
		t.Fatalf("into shared: %v", err)
	}
	if _, err := m.SharedRoot().MoveAll(r, []Move{{"/b.txt", "/docs/b.txt"}}, ""); err != nil || textOf(r, "docs/b.txt") != "b" {
		t.Fatalf("out of shared: %v", err)
	}
	if done, err := r.MoveAll(r, []Move{{"/deep", "/deep"}}, ""); err != nil || len(done) != 0 {
		t.Fatalf("nothing to do: %v %v", done, err)
	}
}

func TestMoveAsksBeforeItReplaces(t *testing.T) {
	_, r := organized(t)
	both := []Move{{"/b.txt", "/docs/b.txt"}, {"/a.txt", "/docs/a.txt"}}
	var taken *TakenError
	if _, err := r.MoveAll(r, both, ""); !errors.As(err, &taken) || !slices.Equal(taken.Paths, []string{"/docs/a.txt"}) {
		t.Fatalf("clash: %v", err)
	}
	if textOf(r, "b.txt") != "b" || textOf(r, "docs/a.txt") != "old a" {
		t.Fatal("something moved before the answer")
	}
	done, err := r.MoveAll(r, both, OnTakenKeep)
	if err != nil || done[1].To != "/docs/a 2.txt" || textOf(r, "docs/a 2.txt") != "a" || textOf(r, "docs/a.txt") != "old a" {
		t.Fatalf("keep both: %v %v", done, err)
	}
	putFile(t, r, "/a.txt", "new a")
	if _, err := r.MoveAll(r, []Move{{"/a.txt", "/docs/a.txt"}}, OnTakenReplace); err != nil || textOf(r, "docs/a.txt") != "new a" {
		t.Fatalf("replace: %v", err)
	}
	putFile(t, r, "/a.txt", "1")
	putFile(t, r, "/docs/deep/a.txt", "2")
	if _, err := r.MoveAll(r, []Move{{"/a.txt", "/x.txt"}, {"/docs/deep/a.txt", "/x.txt"}}, OnTakenReplace); err != nil || textOf(r, "x.txt") != "1" || textOf(r, "x 2.txt") != "2" {
		t.Fatalf("same name twice: %v %s %s", err, textOf(r, "x.txt"), textOf(r, "x 2.txt"))
	}
	hidden(t, r)
}

func TestMoveAllOrNothing(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write everywhere")
	}
	_, r := organized(t)
	locked := filepath.Join(r.Dir, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, r, "/locked/x.txt", "x")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if _, err := r.MoveAll(r, []Move{{"/a.txt", "/docs/a.txt"}, {"/locked/x.txt", "/x.txt"}}, OnTakenReplace); err == nil {
		t.Fatal("a file came out of a locked folder")
	}
	if textOf(r, "a.txt") != "a" || textOf(r, "docs/a.txt") != "old a" {
		t.Fatalf("half a move: %q %q", textOf(r, "a.txt"), textOf(r, "docs/a.txt"))
	}
	hidden(t, r)
}

func TestAMoveNeverReplacesWhatCameMeanwhile(t *testing.T) {
	_, r := organized(t)
	in, err := r.spots()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	at := func(p string) spot {
		t.Helper()
		s, err := in.find(p)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var steps moveSteps
	defer steps.clean()
	if err := steps.move(at("/b.txt"), at("/docs/a.txt"), false); !errors.Is(err, fs.ErrExist) || textOf(r, "docs/a.txt") != "old a" || textOf(r, "b.txt") != "b" {
		t.Fatalf("%v: %q", err, textOf(r, "docs/a.txt"))
	}
	if err := steps.move(at("/a.txt"), at("/moved.txt"), false); err != nil {
		t.Fatal(err)
	}
	putFile(t, r, "/a.txt", "of the bot")
	if err := steps.back(); !errors.Is(err, fs.ErrExist) || textOf(r, "a.txt") != "of the bot" || textOf(r, "moved.txt") != "a" {
		t.Fatalf("%v: %q", err, textOf(r, "a.txt"))
	}
}

func TestAReplacedFileSurvivesAnUndoThatFails(t *testing.T) {
	_, r := organized(t)
	in, err := r.spots()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	from, err := in.find("/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	to, err := in.find("/docs/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	var steps moveSteps
	if err := steps.move(from, to, true); err != nil {
		t.Fatal(err)
	}
	putFile(t, r, "/a.txt", "of the bot")
	if err := steps.back(); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("the undo did not fail: %v", err)
	}
	steps.clean()
	kept, _ := filepath.Glob(filepath.Join(r.Dir, "docs", ".acorn-replaced-*", "old"))
	if len(kept) != 1 || got(t, kept[0]) != "old a" {
		t.Fatalf("the replaced file is lost: %q", kept)
	}
}

func TestFreeName(t *testing.T) {
	used := []string{"a.txt", "a 2.txt", ".profile", "docs"}
	for name, want := range map[string]string{"b.txt": "b.txt", "a.txt": "a 3.txt", ".profile": ".profile 2", "docs": "docs 2"} {
		if got := FreeName(name, func(n string) bool { return slices.Contains(used, n) }); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestMoveStaysInside(t *testing.T) {
	m, r := organized(t)
	if _, err := m.EnsureHome("ben"); err != nil {
		t.Fatal(err)
	}
	ben := m.BotRoot("ben")
	putFile(t, ben, "/secret.txt", "ben")
	if err := os.Symlink(ben.Dir, filepath.Join(r.Dir, "door")); err != nil {
		t.Fatal(err)
	}
	for _, mv := range []Move{
		{"/", "/docs/x"}, {"/shared", "/docs/shared"}, {"/a.txt", "/shared"}, {"/a.txt", "/"},
		{"/door/secret.txt", "/mine.txt"}, {"/a.txt", "/door/a.txt"},
		{"/a.txt", "/none/a.txt"}, {"/none.txt", "/x.txt"}, {"/a.txt", "/b.txt/a.txt"},
		{"/docs", "/docs/deep/docs"}, {"/docs/deep", "/docs"}, {"/a.txt", "/bad\nname"},
	} {
		for _, on := range []OnTaken{"", OnTakenReplace, OnTakenKeep} {
			if done, err := r.MoveAll(r, []Move{mv}, on); err == nil {
				t.Errorf("%v (%s) was done: %v", mv, on, done)
			}
		}
	}
	if _, err := r.NewFolder("/door/x"); !errors.Is(err, ErrOutside) {
		t.Errorf("a folder at another bot: %v", err)
	}
	if _, err := r.MoveAll(r, []Move{{"/../../ben/home/secret.txt", "/mine.txt"}}, ""); err == nil {
		t.Error("..")
	}
	if textOf(ben, "secret.txt") != "ben" || textOf(r, "a.txt") != "a" {
		t.Error("a file moved")
	}
	if _, err := r.MoveAll(r, []Move{{"/door", "/gate"}}, ""); err != nil || textOf(ben, "secret.txt") != "ben" {
		t.Errorf("link: %v", err)
	}
}

func TestNewFolder(t *testing.T) {
	_, r := organized(t)
	e, err := r.NewFolder("/docs/Plans")
	if err != nil || !e.IsDir || e.Path != "/docs/Plans" || e.Name != "Plans" {
		t.Fatalf("%+v %v", e, err)
	}
	var taken *TakenError
	if _, err := r.NewFolder("/docs"); !errors.As(err, &taken) {
		t.Fatalf("taken: %v", err)
	}
	if _, err := r.NewFolder("/none/x"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no parent: %v", err)
	}
}

func unzip(t *testing.T, z *Zip) map[string]string {
	t.Helper()
	var buf bytes.Buffer
	if err := z.Write(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestZip(t *testing.T) {
	m, r := organized(t)
	ctx := context.Background()
	putFile(t, r, "/docs/.agent/token", "secret")
	putFile(t, r, "/docs/.env", "secret")
	putFile(t, m.SharedRoot(), "/s.txt", "s")
	if _, err := m.EnsureHome("ben"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(m.HomeDir("ben"), filepath.Join(r.Dir, "docs", "door")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(r.Dir, "docs", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	z, err := r.Zip(ctx, []string{"/docs"}, 1<<20, 100)
	if err != nil || z.Name != "docs.zip" {
		t.Fatalf("%+v %v", z, err)
	}
	got := unzip(t, z)
	if len(got) != 4 || got["docs/a.txt"] != "old a" || got["docs/deep/c.txt"] != "c" {
		t.Fatalf("folder: %v", got)
	}
	z, err = r.Zip(ctx, []string{"/a.txt", "/docs/a.txt", "/shared"}, 1<<20, 100)
	if err != nil {
		t.Fatal(err)
	}
	got = unzip(t, z)
	if got["a.txt"] != "a" || got["a 2.txt"] != "old a" || got["shared/s.txt"] != "s" {
		t.Fatalf("selection: %v", got)
	}
	if z, err = r.Zip(ctx, []string{"/"}, 1<<20, 100); err != nil {
		t.Fatal(err)
	}
	if got = unzip(t, z); got["Files/b.txt"] != "b" || got["Files/shared/s.txt"] != "" {
		t.Fatalf("home: %v", got)
	}
	if _, err := r.Zip(ctx, []string{"/docs"}, 5, 100); !errors.Is(err, ErrZipTooLarge) {
		t.Errorf("bytes: %v", err)
	}
	if _, err := r.Zip(ctx, []string{"/docs"}, 1<<20, 3); !errors.Is(err, ErrZipTooLarge) {
		t.Errorf("files: %v", err)
	}
	if _, err := r.Zip(ctx, []string{"/docs/door"}, 1<<20, 100); !errors.Is(err, ErrOutside) {
		t.Errorf("another bot: %v", err)
	}
}

func TestZipFollowsNoLateLink(t *testing.T) {
	m, r := organized(t)
	if _, err := m.EnsureHome("ben"); err != nil {
		t.Fatal(err)
	}
	putFile(t, m.BotRoot("ben"), "/c.txt", "ben")
	z, err := r.Zip(context.Background(), []string{"/docs"}, 1<<20, 100)
	if err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(r.Dir, "docs", "deep")
	if err := os.RemoveAll(deep); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(m.HomeDir("ben"), deep); err != nil {
		t.Fatal(err)
	}
	for name, s := range unzip(t, z) {
		if strings.Contains(s, "ben") {
			t.Fatalf("%s came from another bot", name)
		}
	}
}

func TestASpotIsHeldAgainstALateLink(t *testing.T) {
	m, r := organized(t)
	if _, err := m.EnsureHome("ben"); err != nil {
		t.Fatal(err)
	}
	putFile(t, m.BotRoot("ben"), "/c.txt", "ben")
	in, err := r.spots()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	from, err := in.find("/docs/deep/c.txt")
	if err != nil {
		t.Fatal(err)
	}
	to, err := in.find("/got.txt")
	if err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(r.Dir, "docs", "deep")
	if err := os.Rename(deep, deep+"er"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(m.HomeDir("ben"), deep); err != nil {
		t.Fatal(err)
	}
	if err := rename(from, to); err != nil || textOf(r, "got.txt") != "c" || textOf(m.BotRoot("ben"), "c.txt") != "ben" {
		t.Fatalf("%v: got %q", err, textOf(r, "got.txt"))
	}
}
