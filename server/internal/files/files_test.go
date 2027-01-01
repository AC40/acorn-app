package files

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func put(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func got(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func ada(t *testing.T) (m *Manager, root Root, home, outside string) {
	t.Helper()
	m = New(t.TempDir())
	home, err := m.EnsureHome("ada")
	if err != nil {
		t.Fatal(err)
	}
	outside = t.TempDir()
	put(t, filepath.Join(outside, "secret"), "secret")
	return m, m.BotRoot("ada"), home, outside
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func link(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, root Root, p, text string) {
	t.Helper()
	if _, err := root.Write(p, strings.NewReader(text)); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureHomeRefusesABadHandle(t *testing.T) {
	if _, err := New(t.TempDir()).EnsureHome("../x"); err == nil {
		t.Fatal("bad handle accepted")
	}
}

func TestWriteAndOpen(t *testing.T) {
	m, root, home, _ := ada(t)
	write(t, root, "/notes/today.md", "hi")
	f, _, err := root.Open("notes/today.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "hi" {
		t.Errorf("read %q", b)
	}
	write(t, root, "shared/report.txt", "r")
	if got(t, filepath.Join(m.SharedDir(), "report.txt")) != "r" {
		t.Error("not in the shared folder")
	}
	if des, _ := os.ReadDir(filepath.Join(home, "notes")); len(des) != 1 {
		t.Errorf("a half-written file stayed: %v", des)
	}
}

func TestWriteKeepsTheMode(t *testing.T) {
	_, root, home, _ := ada(t)
	for name, mode := range map[string]os.FileMode{"run.sh": 0o755, "key": 0o600, "team": 0o664} {
		p := filepath.Join(home, name)
		put(t, p, "old")
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		write(t, root, name, "new")
		if fi, _ := os.Stat(p); fi.Mode().Perm() != mode || got(t, p) != "new" {
			t.Errorf("%s: %v %q", name, fi.Mode(), got(t, p))
		}
	}
	write(t, root, "fresh.txt", "x")
	if fi, _ := os.Stat(filepath.Join(home, "fresh.txt")); fi.Mode().Perm()&0o600 != 0o600 || fi.Mode().Perm()&0o111 != 0 {
		t.Errorf("a new file: %v", fi.Mode())
	}
}

func TestPathsStayInTheHome(t *testing.T) {
	_, root, home, outside := ada(t)
	for _, p := range []string{"../../../etc/passwd", "/../x", "notes/../../.."} {
		if full, err := root.Resolve(p); err != nil || !within(full, realPath(t, home)) {
			t.Errorf("%s: %s %v", p, full, err)
		}
	}
	link(t, outside, filepath.Join(home, "evil"))
	if _, err := root.Resolve("evil/secret"); !errors.Is(err, ErrOutside) {
		t.Errorf("resolve: %v", err)
	}
	if _, _, err := root.Open("evil/secret"); !errors.Is(err, ErrOutside) {
		t.Errorf("open: %v", err)
	}
	if _, err := root.Write("evil/new", strings.NewReader("x")); !errors.Is(err, ErrOutside) {
		t.Errorf("write: %v", err)
	}
	if _, err := root.List("evil"); !errors.Is(err, ErrOutside) {
		t.Errorf("list: %v", err)
	}
	write(t, root, "a/b.txt", "b")
	link(t, filepath.Join(home, "a"), filepath.Join(home, "to-a"))
	if f, _, err := root.Open("to-a/b.txt"); err != nil {
		t.Error(err)
	} else {
		f.Close()
	}
}

func TestSwappedLinkLeadsNowhere(t *testing.T) {
	_, root, home, outside := ada(t)
	put(t, filepath.Join(home, "x", "secret"), "mine")
	in, err := root.open()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	file, err := in.find("x/secret")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := in.find("x")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(home, "x"), filepath.Join(home, "y")); err != nil {
		t.Fatal(err)
	}
	link(t, outside, filepath.Join(home, "x"))

	if f, _, err := file.open(); err == nil {
		f.Close()
		t.Error("opened a file outside")
	}
	if _, err := file.stat(); err == nil {
		t.Error("looked at a file outside")
	}
	if des, err := dir.readDir(); err == nil {
		t.Errorf("listed a folder outside: %v", des)
	}
	if err := file.save(strings.NewReader("new")); err == nil {
		t.Error("saved a file outside")
	}
	if err := RemoveTreeIn(file.in, file.rel); err == nil {
		t.Error("deleted a file outside")
	}
	if des, _ := os.ReadDir(outside); len(des) != 1 || got(t, filepath.Join(outside, "secret")) != "secret" {
		t.Errorf("the folder outside was changed: %v", des)
	}
}

func TestOpenDoesNotWaitForAPipe(t *testing.T) {
	_, root, home, _ := ada(t)
	if err := syscall.Mkfifo(filepath.Join(home, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		if f, _, err := root.Open("pipe"); err == nil {
			f.Close()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
}

func TestList(t *testing.T) {
	_, root, home, outside := ada(t)
	write(t, root, "notes/today.md", "hi")
	write(t, root, "B.txt", "b")
	write(t, root, "a.txt", "a")
	link(t, filepath.Join(outside, "secret"), filepath.Join(home, "z-out"))
	link(t, filepath.Join(home, "gone"), filepath.Join(home, "broken"))
	list, err := root.List("/")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name)
		if e.Path != "/"+e.Name || e.IsDir != (e.Name == "notes" || e.Name == "shared") {
			t.Errorf("%+v", e)
		}
		if e.Name == "z-out" && e.Size == int64(len("secret")) {
			t.Error("shows the size of a file outside")
		}
	}
	if fmt.Sprint(names) != "[notes shared a.txt B.txt z-out]" {
		t.Errorf("%v", names)
	}
}

func TestBackslashIsPartOfAName(t *testing.T) {
	_, root, home, _ := ada(t)
	write(t, root, "a/b", "keep")
	write(t, root, `a\b`, "odd")
	if f, _, err := root.Open(`a\b`); err != nil {
		t.Error(err)
	} else {
		f.Close()
	}
	if err := root.Delete(`a\b`); err != nil {
		t.Error(err)
	}
	if got(t, filepath.Join(home, "a", "b")) != "keep" {
		t.Error("another file is gone")
	}
	if _, err := os.Lstat(filepath.Join(home, `a\b`)); err == nil {
		t.Error("it is still there")
	}
}

func TestDelete(t *testing.T) {
	_, root, home, outside := ada(t)
	write(t, root, "notes/today.md", "hi")
	for _, p := range []string{"/", "shared", ".."} {
		if err := root.Delete(p); !errors.Is(err, ErrOutside) {
			t.Errorf("%s: %v", p, err)
		}
	}
	link(t, outside, filepath.Join(home, "ext"))
	link(t, filepath.Join(outside, "secret"), filepath.Join(outside, "alias"))
	for _, p := range []string{"ext/secret", "ext/alias"} {
		if err := root.Delete(p); !errors.Is(err, ErrOutside) {
			t.Errorf("%s: %v", p, err)
		}
	}
	if err := root.Delete("ext"); err != nil {
		t.Error(err)
	}
	if des, _ := os.ReadDir(outside); len(des) != 2 {
		t.Errorf("outside: %v", des)
	}
	cache := filepath.Join(home, "notes", "cache")
	put(t, filepath.Join(cache, "x"), "x")
	if err := os.Chmod(cache, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := root.Delete("notes"); err != nil {
		t.Error(err)
	}
	if _, err := os.Lstat(filepath.Join(home, "notes")); !os.IsNotExist(err) {
		t.Error("the folder is still there")
	}
}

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
	data := filepath.Join(t.TempDir(), "data")
	link(t, t.TempDir(), data)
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
		{filepath.Join(realPath(t, home), "out", "r.pdf"), "bot:B1", "/out/r.pdf"},
		{filepath.Join(realPath(t, home), "shared", "s.txt"), "shared", "/s.txt"},
		{filepath.Join(realPath(t, m.SharedDir()), "s.txt"), "shared", "/s.txt"},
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
		filepath.Join(realPath(t, other), "b.txt"),
		filepath.Join(realPath(t, home), "escape", "secret"),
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

func TestTextTypesDoNotDependOnTheComputer(t *testing.T) {
	for ext := range textTypes {
		if err := mime.AddExtensionType(ext, "application/x-of-this-computer"); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{"plan.md": "text/markdown; charset=utf-8", "README.MD": "text/markdown; charset=utf-8",
		"a.txt": "text/plain; charset=utf-8", "a.csv": "text/csv; charset=utf-8", "a.yml": "application/yaml", "a.png": "image/png", "a.unheard-of": "application/octet-stream"} {
		if got := MimeType(name, nil); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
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
	if _, err := m.SaveUpload(strings.Repeat("x", 300), strings.NewReader("hello"), 10); err == nil {
		t.Fatal("a name no disk can hold accepted")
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
	name, err := m.ArchiveName("ada", at)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Archive("ada", name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.BotDir("ada")); !os.IsNotExist(err) {
		t.Fatal("not archived")
	}
	if again, _ := m.ArchiveName("ada", at); again == name {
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

func TestArchiveNameWhenTheFolderCannotBeRead(t *testing.T) {
	m := New(t.TempDir())
	put(t, m.archiveRoot(), "not a folder")
	if name, err := m.ArchiveName("ada", time.Now()); err == nil {
		t.Fatalf("got %q", name)
	}
}
