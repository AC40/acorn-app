package selfupdate

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"acorn/internal/release"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

const userUnit = "0::/user.slice/user-1000.slice/user@1000.service/app.slice/acorn.service\n"

func TestWhoMayReplaceItself(t *testing.T) {
	base := around{goos: "linux", version: "0.3.0", program: "/home/u/.local/bin/acorn", cgroup: userUnit, pid: 7,
		mainPID: func(string, bool) int { return 7 }, writable: func(string) bool { return true }}
	for name, c := range map[string]struct {
		change  func(*around)
		can     bool
		service string
		command string
	}{
		"user service": {func(*around) {}, true, "acorn.service", ""},
		"another unit": {func(a *around) { a.cgroup = strings.Replace(userUnit, "acorn", "mine", 1) }, true, "mine.service", ""},
		// A terminal or a tool that is a service itself started the server:
		// its service must not be restarted.
		"inside another service": {func(a *around) { a.mainPID = func(string, bool) int { return 3 } }, false, "", "acorn update"},
		"in a terminal":          {func(a *around) { a.cgroup = "0::/user.slice/user-1000.slice/session-3.scope" }, false, "", "acorn update"},
		"whole machine":          {func(a *around) { a.cgroup = "0::/system.slice/acorn.service" }, false, "", "sudo acorn update"},
		"root itself":            {func(a *around) { a.cgroup, a.root = "0::/system.slice/acorn.service", true }, true, "acorn.service", ""},
		"not its own program":    {func(a *around) { a.writable = func(string) bool { return false } }, false, "", "acorn update"},
		"docker":                 {func(a *around) { a.docker = true }, false, "", "docker"},
		"development":            {func(a *around) { a.version = "0.3.0-dev" }, false, "", ""},
		"hosted":                 {func(a *around) { a.hosted = true }, false, "", ""},
		"mac service":            {func(a *around) { a.goos, a.launchd = "darwin", MacService }, true, MacService, ""},
		"mac by hand":            {func(a *around) { a.goos, a.launchd = "darwin", "" }, false, "", "acorn update"},
	} {
		a := base
		c.change(&a)
		w := a.way()
		if w.Can != c.can || w.Service != c.service || !strings.Contains(w.Command, c.command) || (c.command == "") != (w.Command == "") || w.Can == (w.Reason != "") {
			t.Errorf("%s: %+v", name, w)
		}
	}
}

type rig struct {
	*Service
	latest   string
	night    string // the newest nightly version
	busy     []string
	blind    error // why nobody can say what works
	launched int
	fails    error
	told     []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{latest: "0.4.0"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		latest := r.latest
		if p, ok := strings.CutPrefix(req.URL.Path, "/nightly"); ok {
			if req.URL.Path, latest = p, r.night; latest == "" {
				w.WriteHeader(404)
				return
			}
		}
		switch {
		case latest == "":
			w.WriteHeader(500)
		case req.URL.Path == "/VERSION":
			_, _ = w.Write([]byte(latest))
		case req.URL.Path == "/SHA256SUMS":
			_, _ = fmt.Fprintf(w, "%x  VERSION\n", sha256.Sum256([]byte(latest)))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	st, err := store.Open(t.Context(), filepath.Join(dir, "acorn.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	source := release.From(srv.URL, release.AnyRelease)
	source.Nightly = srv.URL + "/nightly"
	r.Service = New(Options{Store: st, DataDir: dir, Version: "0.3.0", Source: source,
		Way:    func() Way { return Way{Can: true, Service: "x.service", User: true, Program: "/x"} },
		Busy:   func(context.Context) ([]string, error) { return r.busy, r.blind },
		Tell:   func(_ context.Context, title, body string) { r.told = append(r.told, title+": "+body) },
		Launch: func(Way, string) error { r.launched++; return r.fails }})
	return r
}

func code(err error) string {
	var p *runtime.Problem
	if errors.As(err, &p) {
		return p.Code
	}
	return ""
}

func TestAnUpdateFromTheApp(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	if st := r.Status(ctx); st.State != Idle || st.Newer || st.CheckedAt != nil || !st.Can {
		t.Fatalf("start: %+v", st)
	}
	if err := r.Check(ctx); err != nil || !r.Status(ctx).Newer {
		t.Fatalf("check: %v %+v", err, r.Status(ctx))
	}
	r.busy = []string{"Pip"} // the user saw it and does not want to wait
	if err := r.Start(ctx, false); err != nil || r.launched != 1 {
		t.Fatalf("start: %v, %d", err, r.launched)
	}
	if err := r.Start(ctx, false); code(err) != "update_running" {
		t.Fatalf("twice: %v", err)
	}
	if err := r.Cancel(ctx); code(err) != "update_running" {
		t.Fatalf("cancel: %v", err)
	}
	// What "acorn update" does.
	p := Reporter{Path: ReportPath(r.DataDir)}
	p.Begin("0.3.0")
	p.Found("0.4.0")
	p.Step("Making a backup")
	if st := r.Status(ctx); st.State != Running || st.Step != "Making a backup" || st.To != "0.4.0" {
		t.Fatalf("%+v", st)
	}
	p.End(errors.New("it does not start"))
	if st := r.Status(ctx); st.State != Failed || st.Message != "it does not start" || st.Step != "" {
		t.Fatalf("%+v", st)
	}
	r.Tick(ctx)
	if len(r.told) != 0 {
		t.Fatalf("the user was looking: %v", r.told)
	}
	if err := r.Cancel(ctx); err != nil || r.Status(ctx).State != Idle {
		t.Fatalf("%v %+v", err, r.Status(ctx))
	}
}

func TestNothingToInstallAndNoWay(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	r.latest = "0.3.0"
	if err := r.Start(ctx, false); code(err) != "up_to_date" {
		t.Fatal(err)
	}
	r.latest = ""
	if err := r.Start(ctx, false); code(err) != "unreachable" {
		t.Fatal(err)
	}
	r.latest, r.fails = "0.4.0", errors.New("no systemd")
	if err := r.Start(ctx, false); code(err) != "not_possible" || r.Status(ctx).State != Failed {
		t.Fatalf("%v %+v", err, r.Status(ctx))
	}
	r.Way = func() Way { return Way{Reason: "Docker.", Command: "docker"} }
	if err := r.Start(ctx, false); code(err) != "not_possible" || r.launched != 1 {
		t.Fatalf("%v, %d", err, r.launched)
	}
}

func TestAnUpdateWaitsForTheBots(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	r.busy = []string{"Pip"}
	if err := r.Start(ctx, true); err != nil || r.launched != 0 || r.Status(ctx).State != Waiting {
		t.Fatalf("%v %+v", err, r.Status(ctx))
	}
	r.Tick(ctx)
	r.busy = nil
	r.Tick(ctx) // a short break between two steps
	r.busy = []string{"Pip"}
	r.Tick(ctx)
	r.busy = nil
	r.Tick(ctx)
	if r.launched != 0 {
		t.Fatal("a short break was enough")
	}
	r.blind = errors.New("the database is locked")
	r.Tick(ctx)
	r.Tick(ctx)
	if st := r.Status(ctx); r.launched != 0 || len(st.Busy) != 1 {
		t.Fatalf("launched %d without knowing what works: %+v", r.launched, st)
	}
	r.blind = nil
	r.Tick(ctx)
	r.latest = "" // no internet: it tries again
	r.Tick(ctx)
	if r.launched != 0 || r.Status(ctx).State != Waiting {
		t.Fatalf("%+v", r.Status(ctx))
	}
	r.latest = "0.4.0"
	r.Tick(ctx)
	r.Tick(ctx)
	if r.launched != 1 || r.Status(ctx).State != Running {
		t.Fatalf("%d %+v", r.launched, r.Status(ctx))
	}
	p := Reporter{Path: ReportPath(r.DataDir)}
	p.Begin("0.3.0")
	p.Found("0.4.0")
	p.End(nil)
	r.Tick(ctx)
	r.Tick(ctx)
	if len(r.told) != 1 || !strings.Contains(r.told[0], "0.4.0") {
		t.Fatalf("told: %v", r.told)
	}
	r.told = nil
	// An update that cannot start is told, once. One that is not needed is not.
	for what, c := range map[string]struct {
		change func()
		told   string
	}{
		"no signature":  {func() { r.Source = release.From(r.Source.URL, "") }, "does not trust"},
		"not started":   {func() { r.fails = errors.New("no systemd") }, "no systemd"},
		"already there": {func() { r.latest = "0.3.0" }, ""},
	} {
		source := r.Source
		r.busy = []string{"Pip"}
		if err := r.Start(ctx, true); err != nil {
			t.Fatal(what, err)
		}
		r.busy = nil
		c.change()
		for range 4 {
			r.Tick(ctx)
		}
		if r.waits(ctx) || (c.told == "") != (len(r.told) == 0) || c.told != "" && (len(r.told) != 1 || !strings.Contains(r.told[0], c.told)) {
			t.Errorf("%s: waits %v, told %q", what, r.waits(ctx), r.told)
		}
		r.Source, r.fails, r.latest, r.told = source, nil, "0.4.0", nil
	}
	// The wish can be taken back.
	r.busy = []string{"Pip"}
	if err := errors.Join(r.Start(ctx, true), r.Cancel(ctx)); err != nil || r.Status(ctx).State != Idle {
		t.Fatalf("%v %+v", err, r.Status(ctx))
	}
}

func TestAnUpdateThatBrokeOff(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	now := time.Now()
	write := func(rep Report) {
		t.Helper()
		if err := rep.Write(r.path()); err != nil {
			t.Fatal(err)
		}
	}
	write(Report{Progress: Progress{State: Running, To: "0.4.0"}, PID: os.Getpid(), Started: now})
	if st := r.Status(ctx); st.State != Running {
		t.Fatalf("it works on it: %+v", st)
	}
	const gone = 1<<22 + 1 // above the highest process id
	write(Report{Progress: Progress{State: Running, To: "0.4.0"}, PID: gone, Started: now})
	if st := r.Status(ctx); st.State != Failed || st.Message == "" {
		t.Fatalf("%+v", st)
	}
	write(Report{Progress: Progress{State: Running, To: "0.3.0"}, PID: gone, Started: now}) // the new one runs already
	if st := r.Status(ctx); st.State != Done {
		t.Fatalf("%+v", st)
	}
	// The server began, and "acorn update" is not there yet.
	for ago, broke := range map[time.Duration]bool{59 * time.Second: false, 61 * time.Second: true} {
		rep := Report{Progress: Progress{State: Running}, Started: now.Add(-ago), At: now.Add(-ago)}
		if rep.brokeOff(now) != broke {
			t.Errorf("after %s without a process: broke off %v", ago, !broke)
		}
	}
	_ = os.WriteFile(r.path(), []byte("{"), 0o600)
	if st := r.Status(ctx); st.State != Idle {
		t.Fatalf("%+v", st)
	}
}

func TestAReleaseWithoutASignatureIsNotOffered(t *testing.T) {
	r := newRig(t)
	r.Source = release.From(r.Source.URL, "") // the key of Acorn
	err := r.Start(t.Context(), false)
	if p, ok := err.(*runtime.Problem); !ok || p.Code != "bad_release" || p.Hint == "" {
		t.Fatalf("%v", err)
	}
	if st := r.Status(t.Context()); r.launched != 0 || st.Newer || st.Latest != "" {
		t.Fatalf("launched %d, %+v", r.launched, st)
	}
}

// Everybody on the machine sees the arguments of a program and can ask systemd
// for the environment of a unit.
func TestTheUpdateGetsTheSettingsWithoutShowingThem(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd")
	}
	seen, dataDir := t.TempDir(), t.TempDir()
	fake := `#!/bin/sh
printf '%s\n' "$@" > ` + seen + `/args
for a; do case "$a" in --property=EnvironmentFile=*) cp -p "${a#--property=EnvironmentFile=}" ` + seen + `/settings ;; esac; done
`
	if err := os.WriteFile(filepath.Join(seen, "systemd-run"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", seen+":"+os.Getenv("PATH"))
	t.Setenv("ACORN_MASTER_KEY", `SECRET "$x\y`)
	t.Setenv("MINE", "none of its business")
	if err := launch(Way{Service: "acorn.service", User: true, Program: "/bin/acorn"}, dataDir); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(seen, "args"))
	// Without Type=exec the file can be gone before systemd reads it.
	if got := string(args); strings.Contains(got, "SECRET") || !strings.Contains(got, "\n--property=Type=exec\n") || !strings.HasPrefix(got, "--user\n") || !strings.Contains(got, "\n--\n/bin/acorn\nupdate\n--data\n"+dataDir+"\n") {
		t.Errorf("arguments:\n%s", got)
	}
	settings, _ := os.ReadFile(filepath.Join(seen, "settings"))
	if got := string(settings); !strings.Contains(got, `ACORN_MASTER_KEY="SECRET \"\$x\\y"`+"\n") || strings.Contains(got, "MINE") {
		t.Errorf("settings:\n%s", got)
	}
	if fi, err := os.Stat(filepath.Join(seen, "settings")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("others can read the settings: %v %v", fi, err)
	}
	if left, _ := os.ReadDir(dataDir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
