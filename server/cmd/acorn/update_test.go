package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/doctor"
	"acorn/internal/selfupdate"
)

func TestUpdateGoesInOrGoesBack(t *testing.T) {
	no := errors.New("no")
	for _, c := range []struct {
		name  string
		fails map[string]error // step -> what it answers
		steps string
		exe   string // the program in place at the end
		says  string // "" when the update is in
		lies  string // what the message must not say
		next  string // another name of the new program
	}{
		{name: "all good", steps: "stop save start wait-2 forget", exe: "new"},
		{name: "the service does not stop", fails: map[string]error{"stop": no},
			steps: "stop start", exe: "old", says: "nothing was changed"},
		{name: "it does not stop, so it cannot start either, and still runs", fails: map[string]error{"stop": no, "start": no},
			steps: "stop start wait-1", exe: "old", says: "nothing was changed"},
		{name: "the database cannot be saved", fails: map[string]error{"save": no},
			steps: "stop save start", exe: "old", says: "nothing was changed"},
		{name: "the new program does not go in", next: "gone",
			steps: "stop save forget start", exe: "old", says: "nothing was changed"},
		{name: "no save, and the server stays down", fails: map[string]error{"save": no, "start": no, "wait-1": no},
			steps: "stop save start wait-1", exe: "old", says: "did not start again", lies: "nothing was changed"},
		{name: "the new version does not answer", fails: map[string]error{"wait-2": no},
			steps: "stop save start wait-2 stop back start wait-1", exe: "old", says: "1 runs again as before"},
		{name: "the new version does not start", fails: map[string]error{"start": no},
			steps: "stop save start stop back start", exe: "old", says: "acorn restore", lies: "as before"},
		{name: "the old database does not go back", fails: map[string]error{"wait-2": no, "back": no},
			steps: "stop save start wait-2 stop back start", exe: "old", says: "acorn restore", lies: "as before"},
		{name: "the old version does not answer either", fails: map[string]error{"wait-2": no, "wait-1": no},
			steps: "stop save start wait-2 stop back start wait-1", exe: "old", says: "acorn restore", lies: "as before"},
	} {
		t.Run(c.name, func(t *testing.T) {
			exe, next := programs(t)
			next += c.next
			var steps []string
			step := func(name string) error { steps = append(steps, name); return c.fails[name] }
			u := updater{exe: exe, app: &selfupdate.Reporter{},
				stop:     func() error { return step("stop") },
				start:    func() error { return step("start") },
				database: step,
				wait:     func(version string, _ time.Duration) error { return step("wait-" + version) }}
			err := u.install(next, "1", "2")
			if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
				t.Errorf("says %v, want %q", err, c.says)
			}
			if err != nil && c.lies != "" && strings.Contains(err.Error(), c.lies) {
				t.Errorf("says %v", err)
			}
			if want := strings.Fields(c.steps); !slices.Equal(steps, want) {
				t.Errorf("steps %v, want %v", steps, want)
			}
			if b, err := os.ReadFile(exe); string(b) != c.exe {
				t.Errorf("the program is %q (%v), want %q", b, err, c.exe)
			}
		})
	}
}

// While the server stands, only the two programs move: the new one goes in
// before the start, the old one goes back before the second start.
func TestEachStartFindsItsProgram(t *testing.T) {
	exe, next := programs(t)
	var started []string
	u := updater{exe: exe, app: &selfupdate.Reporter{}, stop: func() error { return nil }, database: func(string) error { return nil },
		start: func() error {
			b, err := os.ReadFile(exe)
			started = append(started, string(b))
			return err
		},
		wait: func(version string, _ time.Duration) error {
			if version == "2" {
				return errors.New("it does not answer")
			}
			return nil
		}}
	if err := u.install(next, "1", "2"); err == nil {
		t.Error("a version that does not answer went in")
	}
	if !slices.Equal(started, []string{"new", "old"}) {
		t.Errorf("started %v", started)
	}
}

// Without the old program at hand there is no way back.
func TestOldProgramCannotGoBack(t *testing.T) {
	exe, next := programs(t)
	u := updater{exe: exe, app: &selfupdate.Reporter{}, stop: func() error { return nil }, start: func() error { return nil },
		database: func(string) error { return nil },
		wait: func(string, time.Duration) error {
			if err := os.Remove(exe + ".previous"); err != nil {
				t.Error(err)
			}
			return errors.New("it does not answer")
		}}
	if err := u.install(next, "1", "2"); err == nil || !strings.Contains(err.Error(), "could not go back") {
		t.Error(err)
	}
}

func programs(t *testing.T) (exe, next string) {
	t.Helper()
	dir := t.TempDir()
	exe, next = filepath.Join(dir, "acorn"), filepath.Join(dir, "next")
	for file, text := range map[string]string{exe: "old", next: "new"} {
		if err := os.WriteFile(file, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return exe, next
}

func TestAskServer(t *testing.T) {
	// A server that listens on one address only does not answer on 127.0.0.1.
	for listen, ask := range map[string]string{"127.0.0.1": "", "127.0.0.2": "127.0.0.2"} {
		ln, err := net.Listen("tcp", listen+":0")
		if err != nil {
			t.Logf("no %s here: %v", listen, err)
			continue
		}
		answer := `{"name": "Box", "version": "1"}`
		s := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, answer)
		})}}
		s.Start()
		addr := net.JoinHostPort(ask, port(ln.Addr().String()))
		if info, err := doctor.AskServer(addr); err != nil || info.Version != "1" || info.Name != "Box" {
			t.Errorf("%s: %+v, %v", addr, info, err)
		}
		if err := waitFor(addr, "2", 0); err == nil || !strings.Contains(err.Error(), "version 1 answers") {
			t.Errorf("%s: %v", addr, err)
		}
		answer = "<html>"
		if _, err := doctor.AskServer(addr); err == nil {
			t.Errorf("%s: another program counts as Acorn", addr)
		}
		s.Close()
	}
}

// The server takes an update for broken off that nobody works on. On a slow
// line it takes longer than that to find the release.
func TestAnUpdateReportsBeforeItAsksForTheRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update.json")
	var asked selfupdate.Report
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked = selfupdate.ReadReport(path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	t.Setenv("ACORN_RELEASE_URL", srv.URL)
	t.Setenv("ACORN_IN_IMAGE", "")
	err := cmdUpdate([]string{"--report", path})
	if err == nil || asked.State != selfupdate.Running || asked.PID != os.Getpid() {
		t.Errorf("%v, and before that %+v", err, asked)
	}
	if end := selfupdate.ReadReport(path); end.State != selfupdate.Failed || end.Message != err.Error() {
		t.Errorf("at the end: %+v", end)
	}
}
