package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func at(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 30, 0, 0, time.Local) }

func (r *rig) ticks(ctx context.Context, n int) {
	for range n {
		r.Tick(ctx)
	}
}

func TestNightlyUpdates(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	now := at(1, 4)
	r.now = func() time.Time { return now }
	way := Way{Can: true, CanAuto: true, Service: "x.service", User: true, Program: "/x"}
	r.Way = func() Way { return way }

	now = at(1, 4)
	r.ticks(ctx, 5)
	if r.Status(ctx).Auto || !r.Status(ctx).CanAuto || r.seen(ctx).Version != "" {
		t.Fatal("nobody asked for it, so it does not even look")
	}
	if err := r.SetAuto(ctx, true); err != nil || !r.Status(ctx).Auto {
		t.Fatal(err)
	}
	r.ticks(ctx, 5)
	now = at(1, 5)
	r.ticks(ctx, 5)
	if r.launched != 0 || r.seen(ctx).Version != "0.4.0" {
		t.Fatalf("a version waits a day: %d %+v", r.launched, r.seen(ctx))
	}
	for _, hour := range []int{6, 12, 23} {
		now = at(2, hour)
		r.ticks(ctx, 100)
	}
	if r.launched != 0 {
		t.Fatal("it installs at night")
	}
	now, r.busy = at(3, 4), []string{"Pip"}
	r.ticks(ctx, 5)
	r.busy = nil
	r.Tick(ctx)
	if r.launched != 0 {
		t.Fatal("something worked a moment ago")
	}
	r.Tick(ctx)
	if r.launched != 1 || r.Status(ctx).State != Running {
		t.Fatalf("%d %+v", r.launched, r.Status(ctx))
	}
	end := func(err error) {
		p := Reporter{Path: ReportPath(r.DataDir)}
		p.Begin("0.3.0")
		p.Found("0.4.0")
		p.End(err)
	}
	end(errors.New("it does not start"))
	r.ticks(ctx, 5)
	if r.launched != 1 || len(r.told) != 1 || !strings.Contains(r.told[0], "does not start") {
		t.Fatalf("%d, told %q", r.launched, r.told)
	}
	now = at(4, 5)
	r.ticks(ctx, 5)
	end(errors.New("it does not start"))
	for day := 5; day < 20; day++ {
		now = at(day, 4)
		r.ticks(ctx, 50)
	}
	if r.launched != 2 {
		t.Fatalf("two tries for a version, not %d", r.launched)
	}
	r.latest = "0.4.1"
	now = at(20, 5)
	r.ticks(ctx, 5)
	now = at(22, 4)
	r.ticks(ctx, 5)
	if r.launched != 3 {
		t.Fatalf("the next version has its own tries: %d", r.launched)
	}
}

func TestAComputerThatSleepsAtNightUpdatesByDay(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	now := at(1, 10)
	r.now = func() time.Time { return now }
	if err := KeepAuto(ctx, r.Store, true); err != nil {
		t.Fatal(err)
	}
	r.Tick(ctx)
	now = at(5, 9)
	r.ticks(ctx, 100)
	if r.launched != 0 {
		t.Fatal("too early")
	}
	now = at(5, 11)
	r.ticks(ctx, quietTicksLate-1)
	if r.launched != 0 {
		t.Fatal("by day it waits longer for quiet")
	}
	r.Tick(ctx)
	if r.launched != 1 {
		t.Fatal(r.launched)
	}
}

func TestNoInternetAtNightIsNotATry(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	now := at(1, 4)
	r.now = func() time.Time { return now }
	if err := KeepAuto(ctx, r.Store, true); err != nil {
		t.Fatal(err)
	}
	r.Tick(ctx)
	now, r.latest = at(3, 4), ""
	r.ticks(ctx, 10)
	if r.launched != 0 || r.seen(ctx).Tries != 0 || len(r.told) != 0 {
		t.Fatalf("%d %+v %q", r.launched, r.seen(ctx), r.told)
	}
	now, r.latest = at(3, 5).Add(20*time.Minute), "0.4.0"
	r.ticks(ctx, 3)
	if r.launched != 1 {
		t.Fatal("it tries again an hour later")
	}
}

func TestTheTimerOfRootWaitsForTheServer(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	now := at(1, 4)
	r.now = func() time.Time { return now }
	r.Way = func() Way { return Way{CanAuto: true, Nightly: true, AutoBefore: true, Service: "acorn.service"} }
	if !r.Auto(ctx) {
		t.Fatal("it was chosen at the installation")
	}
	word := func() (string, bool) {
		w, ok := ReadWord(r.DataDir)
		return w.Version, ok && w.Ready
	}
	r.Tick(ctx)
	if _, ok := ReadWord(r.DataDir); ok {
		t.Fatal("a version waits a day")
	}
	now, r.busy = at(3, 4), []string{"Pip"}
	r.ticks(ctx, 5)
	if v, ready := word(); v != "0.4.0" || ready {
		t.Fatalf("%s %v", v, ready)
	}
	r.busy = nil
	r.ticks(ctx, 2)
	if v, ready := word(); v != "0.4.0" || !ready || r.launched != 0 {
		t.Fatalf("%s %v", v, ready)
	}
	if v, ok := awaitWord(ctx, r.DataDir, r.now, 0); !ok || v != "0.4.0" {
		t.Fatal(v, ok)
	}
	r.afterTimer(ctx)
	if _, ok := ReadWord(r.DataDir); ok || r.seen(ctx).Tries != 1 || len(r.told) != 1 || !strings.Contains(r.told[0], "did not work") {
		t.Fatalf("%+v %q", r.seen(ctx), r.told)
	}
	r.tellTimer(true, true, "0.3.0")
	r.afterTimer(ctx)
	if len(r.told) != 2 || !strings.Contains(r.told[1], "was updated") {
		t.Fatalf("%q", r.told)
	}
	now = at(5, 4)
	r.ticks(ctx, 3)
	if err := r.SetAuto(ctx, false); err != nil {
		t.Fatal(err)
	}
	r.Tick(ctx)
	if _, ok := ReadWord(r.DataDir); ok || r.Auto(ctx) {
		t.Fatal("it was turned off")
	}
}

func TestTheTimerDoesNotWaitForNothing(t *testing.T) {
	dir, now := t.TempDir(), at(1, 4)
	clock := func() time.Time { now = now.Add(30 * time.Second); return now }
	if v, ok := awaitWord(t.Context(), dir, clock, 0); ok || now.Sub(at(1, 4)) > 5*time.Minute {
		t.Fatal(v, now)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err := errors.Join(os.WriteFile(secret, []byte(`{"version":"9.9.9","ready":true}`), 0o600), os.Symlink(secret, wordPath(dir))); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadWord(dir); ok {
		t.Fatal("it followed a link")
	}
}

func TestWhoUpdatesAtNight(t *testing.T) {
	base := around{goos: "linux", version: "0.4.2", program: "/p/acorn", cgroup: userUnit, pid: 7,
		mainPID: func(string, bool) int { return 7 }, writable: func(string) bool { return true }}
	system := func(a *around) { a.cgroup = "0::/system.slice/acorn.service" }
	for name, c := range map[string]struct {
		change                         func(*around)
		canAuto, nightly, before, hint bool
	}{
		"user service":             {func(*around) {}, true, false, false, false},
		"user service, old timer":  {func(a *around) { a.timer = timer{true, true} }, true, false, true, false},
		"mac":                      {func(a *around) { a.goos, a.launchd = "darwin", MacService }, true, false, false, false},
		"whole machine":            {func(a *around) { system(a); a.timer = timer{on: true} }, true, true, false, false},
		"whole machine, old timer": {func(a *around) { system(a); a.timer = timer{true, true} }, true, true, true, false},
		"whole machine, no timer":  {system, false, false, false, true},
		"hosted":                   {func(a *around) { system(a); a.hosted, a.timer = true, timer{true, true} }, false, true, true, false},
		"docker":                   {func(a *around) { a.docker = true }, false, false, false, false},
		"development":              {func(a *around) { a.version = "0.4.2-dev"; a.timer = timer{true, true} }, false, false, false, false},
		"started by hand":          {func(a *around) { a.cgroup = "" }, false, false, false, false},
	} {
		a := base
		c.change(&a)
		w := a.way()
		if w.CanNightlies == a.hosted {
			t.Errorf("%s: nightly versions: %v", name, w.CanNightlies)
		}
		if w.CanAuto != c.canAuto || w.Nightly != c.nightly || w.AutoBefore != c.before || (w.AutoHint != "") != c.hint || (w.AutoCommand != "") != c.hint {
			t.Errorf("%s: %+v", name, w)
		}
	}
}

func TestTheTimerOfTheInstallerStartsAtNight(t *testing.T) {
	script, err := os.ReadFile("../../../deploy/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`OnCalendar=\*-\*-\* (\d\d:\d\d)\\nRandomizedDelaySec=(\d+)min`).FindStringSubmatch(string(script))
	if m == nil {
		t.Fatal("no timer in install.sh")
	}
	first, err := time.ParseInLocation("15:04", m[1], time.Local)
	if err != nil {
		t.Fatal(err)
	}
	delay, err := time.ParseDuration(m[2] + "m")
	if err != nil {
		t.Fatal(err)
	}
	for _, start := range []time.Time{first, first.Add(delay)} {
		if !night(start) {
			t.Errorf("root asks at %s, when the server does not give its word", start.Format("15:04"))
		}
	}
}
