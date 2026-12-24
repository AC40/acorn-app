package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFind(t *testing.T) {
	data := t.TempDir()
	m := New(data)
	for _, h := range []string{"ada", "bob"} {
		if _, err := m.EnsureHome(h); err != nil {
			t.Fatal(err)
		}
	}
	put := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home := m.HomeDir("ada")
	put(filepath.Join(home, "src", "a.go"))
	put(filepath.Join(home, "odd:12"))
	put(filepath.Join(m.HomeDir("bob"), "b.txt"))
	put(filepath.Join(m.SharedDir(), "s.csv"))
	put(filepath.Join(data, "token"))
	if err := os.Symlink(filepath.Join(data, "token"), filepath.Join(home, "leak")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		in, handle, path string
		line             int
	}{
		{"src/a.go", "ada", "/src/a.go", 0},
		{"./src/a.go:12", "ada", "/src/a.go", 12},
		{"src/a.go:12:5", "ada", "/src/a.go", 12},
		{"src/a.go#L7-L9", "ada", "/src/a.go", 7},
		{"~/src/a.go", "ada", "/src/a.go", 0},
		{home + "/src/a.go:3", "ada", "/src/a.go", 3},
		{"file://" + home + "/src", "ada", "/src", 0},
		{"odd:12", "ada", "/odd:12", 0},
		{m.HomeDir("bob") + "/b.txt", "bob", "/b.txt", 0},
		{m.SharedDir() + "/s.csv", "", "/s.csv", 0},
		{"shared/s.csv", "ada", "/shared/s.csv", 0},
	} {
		f, ok := m.Find("ada", c.in)
		if !ok || f.Handle != c.handle || f.File.Path != c.path || f.Line != c.line {
			t.Errorf("%q: %v %+v", c.in, ok, f)
		}
	}
	for _, in := range []string{"", "nope.go", "../../../token", filepath.Join(data, "token"), "leak", "/etc/passwd", "/etc/passwd:1",
		home + "/../../../token", filepath.Join(data, "bots", "ada", "bin")} {
		if f, ok := m.Find("ada", in); ok {
			t.Errorf("%q was found: %+v", in, f)
		}
	}
}
