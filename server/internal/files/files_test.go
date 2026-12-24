package files

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHomeAndSafePaths(t *testing.T) {
	data := t.TempDir()
	m := New(data)
	home, err := m.EnsureHome("ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.EnsureHome("ada"); err != nil {
		t.Fatal("second EnsureHome:", err)
	}
	if _, err := m.EnsureHome("../x"); err == nil {
		t.Fatal("bad handle accepted")
	}
	root := m.BotRoot("ada")
	if _, err := root.Write("/notes/today.md", strings.NewReader("hi")); err != nil {
		t.Fatal(err)
	}
	// Writing through the shared link lands in data/shared.
	if _, err := root.Write("shared/report.txt", strings.NewReader("r")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "shared", "report.txt")); err != nil {
		t.Fatal("shared write:", err)
	}
	for _, p := range []string{"../../../etc/passwd", "/../x", "notes/../../.."} {
		full, err := root.Resolve(p)
		if err == nil && !strings.HasPrefix(full, home) {
			t.Fatalf("%s resolved outside: %s", p, full)
		}
	}
	// A symlink pointing outside is refused.
	os.Symlink("/etc", filepath.Join(home, "evil"))
	if _, err := root.Resolve("evil/passwd"); !errors.Is(err, ErrOutside) {
		t.Fatalf("symlink escape: %v", err)
	}
	list, err := root.List("/")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range list {
		names = append(names, e.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "notes") || !strings.Contains(strings.Join(names, ","), "shared") {
		t.Fatalf("list %v", names)
	}
	f, _, err := root.Open("notes/today.md")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "hi" {
		t.Fatal("content")
	}
	if err := root.Delete("/"); !errors.Is(err, ErrOutside) {
		t.Fatal("deleted root")
	}
	if err := root.Delete("shared"); !errors.Is(err, ErrOutside) {
		t.Fatal("deleted shared link")
	}
	if err := root.Delete("evil"); err != nil {
		t.Fatal("delete link:", err)
	}
	if _, err := os.Stat("/etc/passwd"); err != nil {
		t.Fatal("link target touched")
	}
	if err := root.Delete("notes"); err != nil {
		t.Fatal(err)
	}
	name := m.ArchiveName("ada", time.Now())
	if err := m.Archive("ada", name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.BotDir("ada")); !os.IsNotExist(err) {
		t.Fatal("not archived")
	}
}

// Two sessions of a new bot may start at the same moment.
func TestEnsureHomeAtTheSameTime(t *testing.T) {
	m := New(t.TempDir())
	for i := range 100 {
		handle := fmt.Sprintf("bot%d", i)
		errs := make(chan error, 8)
		for range cap(errs) {
			go func() { _, err := m.EnsureHome(handle); errs <- err }()
		}
		for range cap(errs) {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBotPath(t *testing.T) {
	data := t.TempDir()
	m := New(data)
	home, err := m.EnsureHome("ada")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, "out"), 0o755)
	os.WriteFile(filepath.Join(home, "out", "r.pdf"), []byte("%PDF"), 0o644)
	os.WriteFile(filepath.Join(m.SharedDir(), "s.txt"), []byte("hi"), 0o644)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o644)
	os.Symlink(outside, filepath.Join(home, "escape"))
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(home, "link-file"))
	other, _ := m.EnsureHome("bob")
	os.WriteFile(filepath.Join(other, "b.txt"), []byte("b"), 0o644)

	ok := []struct{ in, root, rel string }{
		{"out/r.pdf", "bot:B1", "/out/r.pdf"},
		{"./out/../out/r.pdf", "bot:B1", "/out/r.pdf"},
		{"~/out/r.pdf", "bot:B1", "/out/r.pdf"},
		{filepath.Join(home, "out", "r.pdf"), "bot:B1", "/out/r.pdf"},
		{"shared/s.txt", "shared", "/s.txt"},
		{"~/shared/s.txt", "shared", "/s.txt"},
		{filepath.Join(m.SharedDir(), "s.txt"), "shared", "/s.txt"},
	}
	for _, c := range ok {
		root, rel, r, err := m.BotPath("ada", "B1", c.in)
		if err != nil || root != c.root || rel != c.rel {
			t.Errorf("%s: %q %q %v", c.in, root, rel, err)
			continue
		}
		if f, _, err := r.Open(rel); err != nil {
			t.Errorf("%s: open %v", c.in, err)
		} else {
			f.Close()
		}
	}
	bad := []string{
		"/etc/passwd",
		"../bob/home/b.txt",
		"~/../../bob/home/b.txt",
		filepath.Join(other, "b.txt"),
		filepath.Join(data, "acorn.db"),
		"escape/secret",
		"link-file",
		"shared/../../bob/home/b.txt",
	}
	for _, in := range bad {
		if _, _, _, err := m.BotPath("ada", "B1", in); err != ErrOutside {
			t.Errorf("%s: err %v, want ErrOutside", in, err)
		}
	}
	if _, _, _, err := m.BotPath("ada", "B1", " "); err == nil {
		t.Error("empty path accepted")
	}
}

func TestSaveUploadLimit(t *testing.T) {
	m := New(t.TempDir())
	up, err := m.SaveUpload("notes.txt", strings.NewReader("hello"), 10)
	if err != nil || up.Size != 5 || up.MimeType != "text/plain" || up.URL != "/api/uploads/"+up.ID {
		t.Fatalf("%+v %v", up, err)
	}
	if _, err := m.SaveUpload("big.bin", strings.NewReader(strings.Repeat("x", 11)), 10); err == nil {
		t.Fatal("over the limit accepted")
	}
	des, _ := os.ReadDir(m.UploadsDir())
	if len(des) != 1 {
		t.Fatalf("left %d upload folders", len(des))
	}
}

func TestArchiveComesBackOrGoes(t *testing.T) {
	data := t.TempDir()
	m := New(data)
	home, err := m.EnsureHome("ada")
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(m.SharedDir(), "keep.txt")
	for p, text := range map[string]string{filepath.Join(home, "notes.txt"): "hi", shared: "shared"} {
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now()
	name := m.ArchiveName("ada", at)
	if err := m.Archive("ada", name); err != nil {
		t.Fatal(err)
	}
	if again := m.ArchiveName("ada", at); again == name {
		t.Fatal("a second archive in the same second would hit the first")
	}
	if got := m.FindArchive("ada", at); got != name {
		t.Fatalf("found %q, want %q", got, name)
	}
	if ok, err := m.Unarchive(name, "ada-2"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if b, _ := os.ReadFile(filepath.Join(m.HomeDir("ada-2"), "notes.txt")); string(b) != "hi" {
		t.Fatal("file did not come back")
	}
	// For good: read-only folders go, the shared folder behind the link stays.
	ro := filepath.Join(m.HomeDir("ada-2"), "cache", "deep")
	if err := os.MkdirAll(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ro, "x"), nil, 0o444)
	_ = os.Chmod(ro, 0o555)
	if err := m.Archive("ada-2", name); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", ".", "..", "../bots", "a/b", "/etc"} {
		if m.DropArchive(bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := m.DropArchive(name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "archive", name)); !os.IsNotExist(err) {
		t.Fatal("archive still there")
	}
	if b, _ := os.ReadFile(shared); string(b) != "shared" {
		t.Fatal("purge followed the shared link")
	}
}
