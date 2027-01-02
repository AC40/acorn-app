package botlimits

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func TestMain(m *testing.M) {
	if n := os.Getenv("ACORN_EAT_MB"); n != "" {
		var mb int
		fmt.Sscan(n, &mb)
		// Not from Go's own memory: that takes twice as much with the race
		// detector, and then the small one can be the largest.
		all, err := syscall.Mmap(-1, 0, mb<<20, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
		if err != nil {
			panic(err)
		}
		for i := range all {
			all[i] = byte(i) | 1
		}
		_, _ = io.Copy(os.Stdout, os.Stdin)
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type rig struct {
	*Service
	t      *testing.T
	st     *store.Store
	mu     sync.Mutex
	events []Event
}

func newRig(t *testing.T, all domain.BotLimits) *rig {
	t.Helper()
	return rigWith(t, true, all)
}

func rigWith(t *testing.T, systemd bool, all domain.BotLimits) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(t.Context(), filepath.Join(dir, "acorn.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, st: st}
	r.Service = New(Config{Store: st, DataDir: dir, Systemd: systemd, Tell: func(_ context.Context, e Event) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.events = append(r.events, e)
	}})
	t.Cleanup(func() {
		r.Close()
		st.Close()
	})
	if err := r.SetAll(t.Context(), all); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) bot(name string) string {
	r.t.Helper()
	id := domain.NewID()
	if err := r.st.CreateBot(r.t.Context(), domain.Bot{ID: id, Handle: strings.ToLower(name), Name: name, ThreadID: domain.NewID(), ApprovalPreset: "balanced"}); err != nil {
		r.t.Fatal(err)
	}
	dir := filepath.Join(r.cfg.DataDir, "bots", strings.ToLower(name))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.t.Fatal(err)
	}
	return dir
}

type program struct {
	in    io.Writer
	out   *bufio.Reader
	ended chan struct{}
}

func (p *program) lives() bool {
	if _, err := io.WriteString(p.in, "alive\n"); err != nil {
		return false
	}
	line, err := p.out.ReadString('\n')
	return err == nil && line == "alive\n"
}

func (r *rig) start(dir, script string) *program {
	r.t.Helper()
	name, args := r.Wrap(dir, nil)("/bin/sh", []string{"-c", script, "x", os.Args[0]})
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	p := &program{in: in, out: bufio.NewReader(out), ended: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(p.ended) }()
	r.t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); <-p.ended })
	return p
}

func (r *rig) state() State {
	r.t.Helper()
	st, err := r.State(r.t.Context())
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

func (r *rig) said(code Code) (Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(r.events, func(e Event) bool { return e.Code == code })
	if i < 0 {
		return Event{}, false
	}
	return r.events[i], true
}

func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	end := time.Now().Add(time.Minute)
	if d, set := r.t.Deadline(); set && d.Add(-10*time.Second).Before(end) {
		end = d.Add(-10 * time.Second)
	}
	for ; time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		r.tick(r.t.Context())
		if ok() {
			return
		}
	}
	r.t.Fatalf("not in time: %s; events %+v, usage %+v", what, r.events, r.state().Usage)
}

func both(t *testing.T, f func(t *testing.T, start func(domain.BotLimits) *rig)) {
	t.Run("systemd", func(t *testing.T) {
		f(t, func(l domain.BotLimits) *rig {
			r := newRig(t, l)
			if r.Kind() != KindSystemd {
				t.Skip("no systemd of the user here")
			}
			return r
		})
	})
	t.Run("watch", func(t *testing.T) {
		f(t, func(l domain.BotLimits) *rig {
			return rigWith(t, false, l)
		})
	})
}

func mb(n int64) *int64 { return domain.Ptr(n << 20) }

func TestMemoryIsHeldForAllProgramsTogether(t *testing.T) {
	both(t, func(t *testing.T, start func(domain.BotLimits) *rig) {
		r := start(domain.BotLimits{Memory: mb(150)})
		ada, bob := r.bot("Ada"), r.bot("Bob")
		other := r.start(bob, `ACORN_EAT_MB=70 "$1"`)
		first := r.start(ada, `ACORN_EAT_MB=60 "$1"`)
		r.until("both eat", func() bool {
			u := r.state().Usage
			return len(u) == 2 && slices.IndexFunc(r.list(), func(g *group) bool { return u[g.id].Memory < 50<<20 }) < 0
		})
		around := r.start(ada, `(ACORN_EAT_MB=230 "$1" &) ; cat`)
		r.until("the note", func() bool { _, ok := r.said(OverMemory); return ok })
		e, _ := r.said(OverMemory)
		if !strings.Contains(e.Text, "Ada needed more than 150 MB of memory") || !strings.Contains(e.Bot, "150 MB") {
			t.Fatalf("event %+v", e)
		}
		for what, p := range map[string]*program{"the other bot": other, "the smaller program": first, "the command around it": around} {
			if !p.lives() {
				t.Errorf("%s was stopped", what)
			}
		}
	})
}

func TestForkBomb(t *testing.T) {
	both(t, func(t *testing.T, start func(domain.BotLimits) *rig) {
		r := start(domain.BotLimits{Processes: domain.Ptr(int64(64))})
		r.start(r.bot("Ada"), `f() { i=0; while [ $i -lt 300 ]; do sleep 20 & i=$((i+1)); done; wait; }; f 2>/dev/null`)
		r.until("the note", func() bool { _, ok := r.said(TooManyProcesses); return ok })
		if e, _ := r.said(TooManyProcesses); !strings.Contains(e.Text, "limit of 64 processes") {
			t.Fatalf("event %+v", e)
		}
		r.until("few are left", func() bool { return r.state().Usage[r.list()[0].id].Processes <= 64 })
	})
}

func (r *rig) times(code Code, botID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if e.Code == code && e.BotID == botID {
			n++
		}
	}
	return n
}

func TestTheProcessLimitIsSaidOncePerEventAndOnlyToItsBot(t *testing.T) {
	const manyAtOnce = `i=0; while [ $i -lt 100 ]; do sleep 2 & i=$((i+1)); done 2>/dev/null; wait`
	for name, script := range map[string]string{
		"in the scope": manyAtOnce,
		"in a cgroup inside the scope": `inner=/sys/fs/cgroup$(cut -d: -f3- /proc/self/cgroup)/inner
mkdir "$inner" && echo $$ >"$inner/cgroup.procs" && echo +pids >"${inner%/inner}/cgroup.subtree_control" || exit
` + manyAtOnce,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, domain.BotLimits{Processes: domain.Ptr(int64(16))})
			if r.Kind() != KindSystemd {
				t.Skip("no systemd of the user here")
			}
			ada, bob := r.bot("Ada"), r.bot("Bob")
			other := r.start(bob, `cat`)
			for event := 1; event <= 2; event++ {
				r.start(ada, script)
				r.until("the note", func() bool { return r.times(TooManyProcesses, r.id("ada")) == event })
				r.until("all have ended", func() bool { return r.state().Usage[r.id("ada")].Processes == 0 })
				if len(r.events) != event {
					t.Fatalf("after event %d: %+v", event, r.events)
				}
				r.group(t.Context(), ada).told = map[Code]time.Time{}
			}
			if !other.lives() {
				t.Error("the other bot was stopped")
			}
		})
	}
}

func TestAProcessLimitReachedBetweenTwoLooksIsSaid(t *testing.T) {
	r := newRig(t, domain.BotLimits{Processes: domain.Ptr(int64(16))})
	if r.Kind() != KindSystemd {
		t.Skip("no systemd of the user here")
	}
	ada := r.bot("Ada")
	<-r.start(ada, `i=0; while [ $i -lt 100 ]; do sleep 0.3 & i=$((i+1)); done 2>/dev/null`).ended
	for end := time.Now().Add(20 * time.Second); r.state().Usage[r.id("ada")].Processes > 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the programs do not end")
		}
	}
	if _, err := os.Stat(filepath.Join(r.cg.dir(r.id("ada")), "pids.peak")); err != nil {
		t.Skip("this kernel keeps nothing of a scope that is gone")
	}
	r.tick(t.Context())
	if n := r.times(TooManyProcesses, r.id("ada")); n != 1 {
		t.Fatalf("said %d times", n)
	}
}

func TestWhichRefusedForksAreTheLimitOfTheBot(t *testing.T) {
	const slice, scope, inner = "", "run-1.scope", "run-1.scope/inner"
	type files map[string]map[string]string
	for _, c := range []struct {
		name         string
		countsAtFork bool
		was, now     files
		want         bool
	}{
		{"6.11: its limit, from any depth", false,
			files{slice: {"pids.events.local": "max 0", "pids.events": "max 0"}},
			files{slice: {"pids.events.local": "max 3", "pids.events": "max 3"}, inner: {"pids.events": "max 0"}}, true},
		{"6.11: a smaller limit that a program set for itself", false,
			files{slice: {"pids.events.local": "max 0", "pids.events": "max 0"}},
			files{slice: {"pids.events.local": "max 0", "pids.events": "max 3"}, scope: {"pids.events": "max 3"}}, false},
		{"7.0: a new bot, first looked at before it has a slice", false,
			files{},
			files{slice: {"pids.events.local": "max 0", "pids.events": "max 0", "pids.max": "64", "pids.peak": "1"}}, false},
		{"7.0: a new bot that reaches its limit at once", false,
			files{},
			files{slice: {"pids.events.local": "max 3", "pids.events": "max 3", "pids.max": "64", "pids.peak": "64"}}, true},
		{"6.8: a new bot, first looked at before it has a slice", false,
			files{},
			files{slice: {"pids.events": "max 0", "pids.max": "64", "pids.peak": "1"}, scope: {"pids.events": "max 0"}}, false},
		{"6.11 with pids_localevents: its limit", true,
			files{slice: {"pids.events.local": "max 0", "pids.events": "max 0", "pids.max": "64", "pids.peak": "3"}},
			files{slice: {"pids.events.local": "max 0", "pids.events": "max 0", "pids.max": "64", "pids.peak": "64"}, scope: {"pids.events": "max 3"}}, true},
		{"6.8: its limit, in a scope", false,
			files{slice: {"pids.events": "max 0", "pids.max": "64", "pids.peak": "64"}, scope: {"pids.events": "max 0"}},
			files{slice: {"pids.events": "max 0", "pids.max": "64", "pids.peak": "64"}, scope: {"pids.events": "max 1"}}, true},
		{"6.8: its limit, deeper", false,
			files{slice: {"pids.events": "max 0", "pids.max": "64", "pids.peak": "64"}},
			files{slice: {"pids.events": "max 0", "pids.max": "64", "pids.peak": "64"}, inner: {"pids.events": "max 1"}}, true},
		{"6.8: the scope is gone before the server looks", false,
			files{slice: {"pids.events": "max 0", "pids.max": "64", "pids.peak": "3"}},
			files{slice: {"pids.events": "max 0", "pids.max": "64", "pids.peak": "64"}}, true},
		{"6.8: another scope with fewer refusals", false,
			files{slice: {"pids.max": "64", "pids.peak": "64"}, scope: {"pids.events": "max 5"}},
			files{slice: {"pids.max": "64", "pids.peak": "64"}, "run-2.scope": {"pids.events": "max 2"}}, true},
		{"6.8: nothing new", false,
			files{slice: {"pids.max": "64", "pids.peak": "64"}, scope: {"pids.events": "max 5"}},
			files{slice: {"pids.max": "64", "pids.peak": "64"}, scope: {"pids.events": "max 5"}}, false},
		{"6.8: a limit above or below that of the bot", false,
			files{slice: {"pids.max": "64", "pids.peak": "3"}},
			files{slice: {"pids.max": "64", "pids.peak": "20"}, scope: {"pids.events": "max 5"}}, false},
		{"6.8: a bot without a limit", false,
			files{slice: {"pids.max": "max", "pids.peak": "3"}},
			files{slice: {"pids.max": "max", "pids.peak": "900"}, scope: {"pids.events": "max 5"}}, false},
		{"6.8: a limit that is now under the old peak", false,
			files{slice: {"pids.max": "64", "pids.peak": "50"}},
			files{slice: {"pids.max": "32", "pids.peak": "50"}}, false},
		{"5.15 has no peak", false,
			files{slice: {"pids.events": "max 0", "pids.max": "64"}},
			files{slice: {"pids.events": "max 0", "pids.max": "64"}, scope: {"pids.events": "max 1"}}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			read := func(tree files) processCounters {
				root := t.TempDir()
				for dir, list := range tree {
					if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
						t.Fatal(err)
					}
					for name, text := range list {
						if err := os.WriteFile(filepath.Join(root, dir, name), []byte(text+"\n"), 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
				p := (&cgroups{countsAtFork: c.countsAtFork}).processCounters(root)
				for dir, n := range p.atFork {
					delete(p.atFork, dir)
					p.atFork[strings.TrimPrefix(dir, root)] = n
				}
				return p
			}
			if got := read(c.now).reachedLimitSince(read(c.was)); got != c.want {
				t.Errorf("reached: %v", got)
			}
		})
	}
}

func TestANewBotHearsOfTheProcessLimitOnlyWhenItReachesIt(t *testing.T) {
	type files map[string]string
	for name, looks := range map[string]struct{ below, reached files }{
		"Linux 7.0": {
			files{"pids.events.local": "max 0", "pids.events": "max 0", "pids.max": "64", "pids.peak": "1"},
			files{"pids.events.local": "max 237", "pids.events": "max 237", "pids.max": "64", "pids.peak": "64"}},
		"Linux 6.8": {
			files{"pids.events": "max 0", "pids.max": "64", "pids.peak": "1"},
			files{"pids.events": "max 0", "pids.max": "64", "pids.peak": "64"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := rigWith(t, false, domain.BotLimits{Processes: domain.Ptr(int64(64))})
			r.cg = &cgroups{root: t.TempDir()}
			t.Cleanup(func() { r.cg = nil })
			g := r.group(t.Context(), r.bot("Ada"))
			slice := r.cg.dir(g.id)
			if err := os.Mkdir(slice, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, look := range []struct {
				files files
				said  int
			}{{looks.below, 0}, {looks.below, 0}, {looks.reached, 1}, {looks.reached, 1}} {
				for name, text := range look.files {
					if err := os.WriteFile(filepath.Join(slice, name), []byte(text+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				r.tick(t.Context())
				if n := r.times(TooManyProcesses, g.id); n != look.said {
					t.Fatalf("with %v said %d times, not %d", look.files, n, look.said)
				}
			}
		})
	}
}

func TestHowTheMountCountsRefusedForks(t *testing.T) {
	for mounts, want := range map[string]bool{
		"cgroup2 /sys/fs/cgroup cgroup2 rw,nosuid,nsdelegate,memory_recursiveprot 0 0\n":                     false,
		"proc /proc proc rw 0 0\ncgroup2 /sys/fs/cgroup cgroup2 rw,nsdelegate,pids_localevents 0 0\n":        true,
		"x /pids_localevents ext4 rw,pids_localevents 0 0\ncgroup2 /sys/fs/cgroup cgroup2 rw,relatime 0 0\n": false,
	} {
		if got := refusalsCountAtFork(mounts); got != want {
			t.Errorf("%q: %v", mounts, got)
		}
	}
}

func (r *rig) id(handle string) string {
	b, err := r.st.Bot(r.t.Context(), handle)
	if err != nil {
		r.t.Fatal(err)
	}
	return b.ID
}

func TestOwnLimitAndChangeWhileItRuns(t *testing.T) {
	both(t, func(t *testing.T, start func(domain.BotLimits) *rig) {
		r := start(domain.BotLimits{})
		dir := r.bot("Ada")
		r.start(dir, `ACORN_EAT_MB=200 "$1"`)
		r.until("it eats", func() bool { return r.state().Usage[r.list()[0].id].Memory > 190<<20 })
		if err := r.st.UpdateBot(t.Context(), r.id("ada"), func(b *domain.Bot) error {
			b.Limits = &domain.BotLimits{Memory: mb(60)}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		r.review(t.Context())
		// The kernel moves what runs into swap first; more does not fit.
		r.start(dir, `ACORN_EAT_MB=120 "$1"`)
		r.until("the note", func() bool { e, ok := r.said(OverMemory); return ok && e.BotID == r.id("ada") })
	})
}

func TestNoWayOut(t *testing.T) {
	r := newRig(t, domain.BotLimits{Memory: mb(150)})
	if r.Kind() != KindSystemd {
		t.Skip("no systemd of the user here")
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("no bubblewrap")
	}
	dir := r.bot("Ada")
	name, args := r.Wrap(dir, func(p string, a []string) (string, []string) {
		return bwrap, append([]string{"--ro-bind", "/", "/", "--dev-bind", "/dev", "/dev", "--unshare-pid", "--proc", "/proc",
			"--die-with-parent", "--tmpfs", "/tmp", "--tmpfs", fmt.Sprintf("/run/user/%d", os.Getuid()), "--", p}, a...)
	})("/bin/sh", []string{"-c", `
me=/sys/fs/cgroup$(cut -d: -f3- /proc/self/cgroup); up=$(dirname "$me")
echo in "$up"
echo max > "$up/memory.max" && echo RAISED
echo $$ > /sys/fs/cgroup/user.slice/user-$(id -u).slice/user@$(id -u).service/app.slice/cgroup.procs && echo MOVED
mkdir "$up/x" && echo MADE
systemd-run --user --scope -q true && echo USERBUS
DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$(id -u)/bus systemd-run --user --scope -q true && echo USERBUS2
systemd-run --no-ask-password --scope -q true && echo SYSTEMBUS
echo -1000 > /proc/self/oom_score_adj && echo OOM
true`})
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	if !strings.Contains(string(out), "in "+r.cg.dir(r.list()[0].id)) {
		t.Fatalf("not in its slice: %s", out)
	}
	for _, bad := range []string{"RAISED", "MOVED", "MADE", "USERBUS", "SYSTEMBUS", "OOM"} {
		for line := range strings.Lines(string(out)) {
			if strings.TrimSpace(line) == bad || strings.TrimSpace(line) == bad+"2" {
				t.Errorf("a bot got out (%s):\n%s", bad, out)
			}
		}
	}
}

func TestProcessorShare(t *testing.T) {
	r := newRig(t, domain.BotLimits{CPU: domain.Ptr(int64(5))})
	if r.Kind() != KindSystemd || !slices.Contains(r.state().Can, "cpu") {
		t.Skip("no processor limit here")
	}
	name, args := r.Wrap(r.bot("Ada"), nil)("/bin/bash", []string{"-c", `for i in 1 2 3 4; do (while [ $SECONDS -lt 2 ]; do :; done) & done; wait; times`})
	cmd := exec.Command(name, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	used := cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	if most := time.Duration(goruntime.NumCPU()) * 3 * time.Second / 20 * 2; used > most {
		t.Fatalf("%v of the processor, more than %v", used, most)
	}
}

func TestDisk(t *testing.T) {
	r := newRig(t, domain.BotLimits{Disk: mb(3), DiskStop: domain.Ptr(true)})
	dir := r.bot("Ada")
	write := func(name string, mb int) {
		if err := os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte{7}, mb<<20), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a", 2)
	sleeps := r.start(dir, `sleep 60`)
	g := r.list()[0]
	r.until("it runs", func() bool { return r.usage(g).Processes > 0 })
	r.checkDisk(t.Context(), g)
	write("b", 4)
	r.checkDisk(t.Context(), g)
	select {
	case <-sleeps.ended:
	case <-time.After(10 * time.Second):
		t.Fatal("it still runs")
	}
	if e, ok := r.said(DiskStop); !ok || !strings.Contains(e.Text, "larger than its limit of 3 MB") {
		t.Fatalf("events %+v", r.events)
	}
	if err := os.Truncate(filepath.Join(dir, "b"), 2<<20); err != nil {
		t.Fatal(err)
	}
	again := r.start(dir, `exec cat`)
	r.until("it runs again", func() bool { return r.usage(g).Processes > 0 })
	r.checkDisk(t.Context(), g)
	if !again.lives() {
		t.Fatal("a bot that deletes was stopped")
	}
	if err := r.SetAll(t.Context(), domain.BotLimits{Disk: mb(3)}); err != nil {
		t.Fatal(err)
	}
	if err := r.setWarned(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	g.warned = false
	r.checkDisk(t.Context(), g)
	g.warned, g.told = false, map[Code]time.Time{}
	r.checkDisk(t.Context(), g)
	n := 0
	for _, e := range r.events {
		if e.Code == OverDisk {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d warnings: %+v", n, r.events)
	}
}

func TestDefaults(t *testing.T) {
	for _, c := range []struct {
		name                          string
		machine, disk, memory, warnAt int64
	}{
		{"unknown", 0, 0, 4 * gb, 5 * gb},
		{"negative", -1, -1, 4 * gb, 5 * gb},
		{"below the first steps", gb / 2, 3 * gb, 1 * gb, 5 * gb},
		{"2 GB", 2 * gb, 10 * gb, 1 * gb, 5 * gb},
		{"just under 4 GB", 39 * gb / 10, 40 * gb, 2 * gb, 10 * gb},
		{"between two steps", 10 * gb, 60 * gb, 4 * gb, 10 * gb},
		{"8 GB", 8 * gb, 80 * gb, 4 * gb, 20 * gb},
		{"16 GB", 16 * gb, 160 * gb, 8 * gb, 50 * gb},
		{"31.34 GB", 3134 * gb / 100, 1927 * gb / 10, 16 * gb, 50 * gb},
		{"64 GB", 64 * gb, 1000 * gb, 32 * gb, 200 * gb},
		{"over the last steps", 1024 * gb, 16000 * gb, 128 * gb, 1000 * gb},
	} {
		l := defaultsFor(Machine{Memory: c.machine, Processors: 4, Disk: c.disk})
		if *l.Memory != c.memory || *l.Disk != c.warnAt {
			t.Errorf("%s: memory %s, disk %s; want %s, %s", c.name, size(*l.Memory), size(*l.Disk), size(c.memory), size(c.warnAt))
		}
		if *l.Processes != 4096 || *l.CPU != 0 || *l.DiskStop {
			t.Errorf("%s: %+v", c.name, l)
		}
	}
	got := strings.Join(properties(domain.BotLimits{Memory: domain.Ptr(int64(0)), CPU: domain.Ptr(int64(50))}, 8), " ")
	if got != "MemoryMax=infinity MemorySwapMax=infinity TasksMax=infinity CPUQuota=400%" {
		t.Fatal(got)
	}
	if m := readMachine("/"); m.Memory < gb/4 || m.Disk < gb {
		t.Fatalf("machine %+v on %s", m, goruntime.GOOS)
	}
}

func TestParsePS(t *testing.T) {
	ps := parsePS("  1     0  1 1200 Thu Dec 25 10:11:12 2026 /sbin/launchd\n 77 1 70 2048 Thu Dec 25 10:11:12 2026 /Applications/A B.app/x y\nbad\n")
	if len(ps) != 2 || ps[77].memory != 2<<20 || ps[77].parent != 1 || ps[77].family != 70 || ps[77].name != "x y" || ps[1].start != "Thu Dec 25 10:11:12 2026" {
		t.Fatalf("%+v", ps)
	}
}

func TestCommandStaysOutOfTheJournal(t *testing.T) {
	c := &cgroups{run: "/run/user/1", name: "acornbots-1"}
	_, args := c.command("x", "/bin/sh", []string{"-c", "secret"})
	if !slices.Contains(args, "--description=A command of an Acorn bot") {
		t.Fatal(args)
	}
}

func TestStopLeavesNoRulesBehind(t *testing.T) {
	c, err := newCgroups(t.TempDir(), domain.BotLimits{Memory: mb(300)})
	if err != nil {
		t.Skip(err)
	}
	if err := c.set(t.Context(), "ada", []string{"MemoryMax=200M"}); err != nil {
		t.Fatal(err)
	}
	rules := func() []string {
		found, _ := filepath.Glob(filepath.Join(c.run, "systemd", "user.control", c.name+"-*"))
		return found
	}
	if len(rules()) == 0 {
		t.Fatal("systemd keeps its rules in another place")
	}
	c.stop()
	if left := rules(); len(left) > 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func (r *rig) broken() {
	r.t.Helper()
	if err := r.st.SetSetting(r.t.Context(), settingKey, "{"); err != nil {
		r.t.Fatal(err)
	}
}

func TestLimitsThatCannotBeReadStay(t *testing.T) {
	r := rigWith(t, false, domain.BotLimits{Memory: mb(150)})
	dir := r.bot("Ada")
	g := r.group(t.Context(), dir)
	r.broken()
	if _, err := r.State(t.Context()); err == nil {
		t.Error("the settings page shows limits that nobody set")
	}
	if _, err := r.For(t.Context(), g.id); err == nil {
		t.Error("a bot has limits that nobody set")
	}
	r.review(t.Context())
	if *g.limits.Memory != 150<<20 {
		t.Errorf("a review changed the limit to %d", *g.limits.Memory)
	}
	if r.group(t.Context(), dir) != g || *g.limits.Memory != 150<<20 {
		t.Errorf("the next command changed the limit to %d", *g.limits.Memory)
	}
	r.st.Close()
	if r.group(t.Context(), dir) != g || *g.limits.Memory != 150<<20 {
		t.Error("the bot lost its group")
	}
}

func TestTheSafetyCheckHasNoLimitsOfABot(t *testing.T) {
	r := rigWith(t, false, domain.BotLimits{Memory: mb(150)})
	r.bot("Review")
	if err := r.st.UpdateBot(t.Context(), r.id("review"), func(b *domain.Bot) error {
		b.Limits = &domain.BotLimits{Memory: mb(5000)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if l, err := r.For(t.Context(), groupReview); err != nil || *l.Memory != 150<<20 {
		t.Fatalf("%d, %v", *l.Memory, err)
	}
	if g := r.group(t.Context(), filepath.Join(r.cfg.DataDir, "review")); g.id != groupReview || *g.limits.Memory != 150<<20 {
		t.Fatalf("%s has %d", g.id, *g.limits.Memory)
	}
}

func TestADeletedBotIsForgotten(t *testing.T) {
	r := rigWith(t, false, domain.BotLimits{})
	g := r.group(t.Context(), r.bot("Ada"))
	if err := r.st.DeleteBot(t.Context(), g.id, time.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	r.review(t.Context())
	if len(r.list()) != 1 {
		t.Fatal("forgotten while a command of it can still start")
	}
	g.used = time.Now().Add(-time.Minute)
	r.review(t.Context())
	if len(r.list()) != 0 {
		t.Fatal("a deleted bot stays")
	}
}

func TestCloseEndsWhatLeftItsCommand(t *testing.T) {
	setsid, err := exec.LookPath("setsid")
	if err != nil {
		t.Skip("no setsid")
	}
	both(t, func(t *testing.T, start func(domain.BotLimits) *rig) {
		r := start(domain.BotLimits{})
		dir := r.bot("Ada")
		file := filepath.Join(dir, "pid")
		r.start(dir, setsid+` sh -c 'echo $$ >`+file+`; exec sleep 60' & sleep 60`)
		var pid int
		r.until("it runs", func() bool {
			b, _ := os.ReadFile(file)
			n, _ := fmt.Sscan(string(b), &pid)
			return n == 1 && r.usage(r.list()[0]).Processes >= 2
		})
		r.tick(t.Context())
		r.Close()
		if _, ok := processes()[pid]; ok {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("it still runs")
		}
	})
}

func fakeSystemd(t *testing.T) (c *cgroups, said func() string) {
	t.Helper()
	bin := t.TempDir()
	// The path of a socket must be short.
	run, err := os.MkdirTemp("", "acorn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	log := filepath.Join(bin, "log")
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho \"$@\" >>"+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if err := os.MkdirAll(filepath.Join(run, "systemd"), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(run, "systemd", "private"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return &cgroups{run: run, name: "acornbots-1", root: t.TempDir()}, func() string {
		b, _ := os.ReadFile(log)
		_ = os.Remove(log)
		return string(b)
	}
}

func TestASystemdThatStartedAgainGetsTheLimitsAgain(t *testing.T) {
	r := rigWith(t, false, domain.BotLimits{Memory: mb(150)})
	c, said := fakeSystemd(t)
	r.cg = c
	dir := r.bot("Ada")
	wrap := r.Wrap(dir, nil)
	id := r.id("ada")
	limits := func(what string, want bool) {
		t.Helper()
		wrap("/bin/true", nil)
		s := said()
		if got := strings.Contains(s, topSlice+" MemoryMax=90%") && strings.Contains(s, c.slice(id)+" MemoryMax=157286400"); got != want {
			t.Fatalf("%s: systemd was told %q", what, s)
		}
	}
	limits("the first command", true)
	if err := os.Mkdir(c.dir(id), 0o700); err != nil {
		t.Fatal(err)
	}
	limits("the second command", false)
	if err := os.Remove(c.dir(id)); err != nil {
		t.Fatal(err)
	}
	limits("after a new start of systemd", true)
}

func TestWhatTheKernelCounted(t *testing.T) {
	r := rigWith(t, false, domain.BotLimits{Memory: mb(150)})
	r.cg, _ = fakeSystemd(t)
	dir := r.bot("Ada")
	id := r.id("ada")
	if err := os.Mkdir(r.cg.dir(id), 0o700); err != nil {
		t.Fatal(err)
	}
	tick := func(counted string) (texts []string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(r.cg.dir(id), "memory.events"), []byte(counted), 0o600); err != nil {
			t.Fatal(err)
		}
		r.events = nil
		r.tick(t.Context())
		for _, e := range r.events {
			texts = append(texts, e.Text)
		}
		return texts
	}
	g := r.group(t.Context(), dir)
	if got := tick("oom 0\noom_kill 1\n"); len(got) != 1 || !strings.HasPrefix(got[0], "The server ran out of memory") {
		t.Errorf("a full machine: %q", got)
	}
	g.told = map[Code]time.Time{}
	if got := tick("oom 1\noom_kill 2\n"); len(got) != 1 || !strings.Contains(got[0], "needed more than 150 MB") {
		t.Errorf("over its own limit: %q", got)
	}

	if err := r.st.DeleteBot(t.Context(), id, time.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	g.used = time.Now().Add(-time.Minute)
	r.review(t.Context())
	if err := r.st.RestoreBot(t.Context(), id, "ada", time.Now()); err != nil {
		t.Fatal(err)
	}
	if again := r.group(t.Context(), dir); again == g {
		t.Fatal("the group was not forgotten")
	}
	if got := tick("oom 1\noom_kill 2\n"); len(got) != 0 {
		t.Errorf("after the return of the bot: %q", got)
	}
}

func TestAFullDiskIsSaidOnce(t *testing.T) {
	r := rigWith(t, false, domain.BotLimits{Disk: mb(1)})
	dir := r.bot("Ada")
	if err := os.WriteFile(filepath.Join(dir, "a"), bytes.Repeat([]byte{7}, 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.DB().Exec(`CREATE TRIGGER full BEFORE INSERT ON settings WHEN NEW.key = '` + warnedKey + `' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	g := r.group(t.Context(), dir)
	for range 2 {
		g.told = map[Code]time.Time{}
		r.checkDisk(t.Context(), g)
	}
	if len(r.events) != 1 {
		t.Errorf("%d warnings", len(r.events))
	}
}

func TestWhatALimitDidInWords(t *testing.T) {
	for _, c := range []struct {
		r    reached
		want string
	}{
		{reached{code: OverMemory, limit: 150 << 20, program: "node"}, "The programs of Ada needed more than 150 MB of memory, so the server stopped the largest program (node)."},
		{reached{code: OverMemory, limit: 150 << 20, machineFull: true}, "The server ran out of memory, so it stopped the largest program of Ada."},
		{reached{code: TooManyProcesses, limit: 64}, "The programs of Ada reached the limit of 64 processes."},
		{reached{code: OverDisk, limit: 3 << 20}, "The folder of Ada is now larger than 3 MB."},
		{reached{code: DiskStop, limit: 3 << 20}, "The folder of Ada is larger than its limit of 3 MB"},
	} {
		if user, bot := c.r.words("Ada"); !strings.HasPrefix(user, c.want) || strings.Contains(bot, "Ada") || bot == "" {
			t.Errorf("%+v: %q / %q", c.r, user, bot)
		}
	}
}

func TestNoSystemdIsGuessedPastTheNetworkRulesOfTheService(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("only Linux has systemd")
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if c, err := newCgroups(t.TempDir(), defaultsFor(readMachine("/"))); err == nil || !strings.Contains(err.Error(), "XDG_RUNTIME_DIR") {
		t.Fatalf("%+v, %v", c, err)
	}
}

func TestTheStepsAreThoseOfTheSettings(t *testing.T) {
	swift, err := os.ReadFile("../../../apple/AcornKit/Sources/AcornUI/Settings/LimitSettings.swift")
	if err != nil {
		t.Fatal(err)
	}
	for name, steps := range map[string][]int64{"memory": memorySteps, "disk": diskSteps} {
		list := strings.Join(strings.Fields(strings.Trim(fmt.Sprint(steps), "[]")), ", ")
		if !regexp.MustCompile(`func ` + name + `\(.*steps\(\[` + list + `\]`).Match(swift) {
			t.Errorf("%s: the app does not have the steps %s", name, list)
		}
	}
}
