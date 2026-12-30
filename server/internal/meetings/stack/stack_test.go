package stack

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestTheStatusWaitsOnlyForASeatThatDoesNotAnswer(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	dir := t.TempDir()
	if _, err := write(Options{Dir: dir, Project: "p", Seats: 2}); err != nil {
		t.Fatal(err)
	}
	env, err := readEnv(filepath.Join(dir, "joiner.env"))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		workers     string
		seats, busy int
		waited      bool
	}{
		"all answer":     {`{"jobs@a": [], "seat@b": [], "seat@c": [{"id": "1"}]}`, 2, 1, false},
		"one is missing": {`{"jobs@a": [{"id": "2"}], "seat@b": []}`, 1, 0, true},
		"none answers":   {`{}`, 0, 0, true},
	} {
		cmd := exec.Command(python, "testdata/joiner_status.py", filepath.Join(dir, "acorn_urls.py"), c.workers)
		cmd.Env = os.Environ()
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		cmd.Stderr = os.Stderr
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got struct {
			Status struct{ Seats, Busy int }
			Waited bool
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s: %s: %v", name, raw, err)
		}
		if got.Status.Seats != c.seats || got.Status.Busy != c.busy || got.Waited != c.waited {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
