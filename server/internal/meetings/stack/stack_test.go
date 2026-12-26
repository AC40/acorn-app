package stack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The database and the stored credentials of the stack were made with these
// keys, so a second setup must not make new ones.
func TestASecondSetupKeepsKeysAndPorts(t *testing.T) {
	dir := t.TempDir()
	first, err := write(Options{Dir: dir, Project: "p", AcornPort: 7000, Seats: 3})
	if err != nil {
		t.Fatal(err)
	}
	env := func() string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, "joiner.env"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	before := env()
	again, err := write(Options{Dir: dir, AcornPort: 7000})
	if err != nil {
		t.Fatal(err)
	}
	if again != first || again.Project != "p" || again.Seats != 3 || first.Key == "" || first.URL == "http://"+first.StorageAddr {
		t.Errorf("first %+v\nthen  %+v", first, again)
	}
	if env() != before || !strings.Contains(before, "\nPOSTGRES_PASSWORD=") {
		t.Error("the settings changed")
	}
	if loaded, err := Load(dir); err != nil || loaded != first {
		t.Errorf("%+v %v", loaded, err)
	}
}

func TestSetupStopsWhenItCannotReadItsFiles(t *testing.T) {
	for name, spoil := range map[string]func(path string) error{
		connectionFile: func(p string) error { return os.WriteFile(p, []byte("{"), 0o600) },
		"joiner.env": func(p string) error {
			if os.Geteuid() == 0 {
				t.Skip("root reads every file")
			}
			return os.Chmod(p, 0)
		},
	} {
		dir := t.TempDir()
		if _, err := write(Options{Dir: dir, Project: "p"}); err != nil {
			t.Fatal(err)
		}
		if err := spoil(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := write(Options{Dir: dir}); err == nil || !strings.Contains(err.Error(), filepath.Join(dir, name)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
