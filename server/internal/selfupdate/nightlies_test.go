package selfupdate

import (
	"errors"
	"testing"
	"time"
)

func TestNightlyVersions(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	r.latest, r.night = "0.3.0", "0.3.1-nightly.7"
	now := at(1, 12)
	r.now = func() time.Time { return now }
	r.Way = func() Way {
		return Way{Can: true, CanAuto: true, CanNightlies: true, Service: "x.service", User: true, Program: "/x"}
	}

	if err := errors.Join(r.Check(ctx), r.SetAuto(ctx, true)); err != nil {
		t.Fatal(err)
	}
	if st := r.Status(ctx); st.Newer || st.Nightlies || !st.CanNightlies {
		t.Fatalf("nobody asked for them: %+v", st)
	}
	if err := r.SetNightlies(ctx, true); err != nil {
		t.Fatal(err)
	}
	if st := r.Status(ctx); !st.Newer || st.Latest != "0.3.1-nightly.7" || !st.Nightlies {
		t.Fatalf("it is there at once: %+v", st)
	}

	// The next night, without the day that a release waits.
	r.ticks(ctx, 100)
	if r.launched != 0 {
		t.Fatal("not at noon")
	}
	now = at(2, 4)
	r.ticks(ctx, 3)
	if r.launched != 1 {
		t.Fatal(r.launched)
	}
	p := Reporter{Path: ReportPath(r.DataDir)}
	p.Begin("0.3.0")
	p.Found("0.3.1-nightly.7")
	p.End(errors.New("it does not start"))
	now = at(2, 5)
	r.ticks(ctx, 100)
	if r.launched != 1 {
		t.Fatal("after a failure it waits a day")
	}

	if err := r.SetNightlies(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := r.Status(ctx); st.Newer || st.Latest != "0.3.0" || st.Nightlies || r.seen(ctx).Version != "0.3.0" {
		t.Fatalf("turned off: %+v", st)
	}
}

// A computer that sleeps at night takes a nightly version the next day,
// before another one starts the wait again.
func TestNightlyVersionsByDay(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	r.night = "0.5.0-nightly.7"
	now := at(1, 20)
	r.now = func() time.Time { return now }
	r.Way = func() Way {
		return Way{Can: true, CanAuto: true, CanNightlies: true, Service: "x.service", User: true, Program: "/x"}
	}
	if err := errors.Join(r.SetAuto(ctx, true), r.SetNightlies(ctx, true)); err != nil {
		t.Fatal(err)
	}
	now = at(2, 7)
	r.ticks(ctx, 100)
	if r.launched != 0 {
		t.Fatal("too early")
	}
	now = at(2, 9)
	r.ticks(ctx, quietTicksLate)
	if r.launched != 1 {
		t.Fatal(r.launched)
	}
}

func TestWhoHasNoNightlyVersions(t *testing.T) {
	r, ctx := newRig(t), t.Context()
	r.Way = func() Way { return Way{Reason: "Somebody runs this server for you."} }
	if err := r.SetNightlies(ctx, true); code(err) != "not_possible" || r.Nightlies(ctx) {
		t.Fatal(err)
	}
	r = newRig(t)
	r.Way = func() Way { return Way{CanNightlies: true} }
	r.Source.Nightly = "" // releases from another place
	if err := r.SetNightlies(ctx, true); code(err) != "not_possible" || r.Status(ctx).CanNightlies {
		t.Fatal(err)
	}
	// A nightly version is no development build.
	a := around{goos: "linux", version: "0.4.5-nightly.9", program: "/p/acorn", cgroup: userUnit, pid: 7,
		mainPID: func(string, bool) int { return 7 }, writable: func(string) bool { return true }}
	if w := a.way(); !w.Can || !w.CanAuto {
		t.Fatalf("%+v", w)
	}
}
