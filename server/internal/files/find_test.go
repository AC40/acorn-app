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
	home := m.HomeDir("ada")
	put(t, filepath.Join(home, "src", "a.go"), "x")
	put(t, filepath.Join(home, "odd:12"), "x")
	put(t, filepath.Join(m.HomeDir("bob"), "b.txt"), "x")
	put(t, filepath.Join(m.SharedDir(), "s.csv"), "x")
	put(t, filepath.Join(data, "token"), "x")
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
		{"~", "ada", "/", 0},
		{m.SharedDir(), "", "/", 0},
	} {
		f, ok := m.Find("ada", c.in)
		if !ok || f.Handle != c.handle || f.File.Path != c.path || f.Line != c.line {
			t.Errorf("%q: %v %+v", c.in, ok, f)
		}
	}
	for in, name := range map[string]string{"~": "home", m.SharedDir(): "shared", "shared": "shared"} {
		if f, _ := m.Find("ada", in); f.File.Name != name {
			t.Errorf("%q has the name %q", in, f.File.Name)
		}
	}
	for _, in := range []string{"", "nope.go", "../../../token", filepath.Join(data, "token"), "leak", "/etc/passwd", "/etc/passwd:1",
		home + "/../../../token", filepath.Join(data, "bots", "ada", "bin")} {
		if f, ok := m.Find("ada", in); ok {
			t.Errorf("%q was found: %+v", in, f)
		}
	}
}
