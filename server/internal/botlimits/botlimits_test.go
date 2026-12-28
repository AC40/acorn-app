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

// TestMain lets the test program itself be the hungry one: hosts without
// Python have it too, and it names its own size.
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
		_, _ = io.Copy(os.Stdout, os.Stdin) // it answers, see lives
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

// program is a command of a bot that runs.
type program struct {
	in    io.Writer
	out   *bufio.Reader
	ended chan struct{}
}

// lives asks a program that repeats its input. One that was stopped does not
// answer, also when it is not gone yet.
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

// until ticks like Run, but faster, and waits for as long as the test may
// take: how fast the kernel moves memory into swap depends on what else the
// machine does.
func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	end := time.Now().Add(time.Minute)
	if d, set := r.t.Deadline(); set {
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

// both runs a test with systemd, where the machine has it, and with the
// watch of the server.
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
		// Another bot and the first program of Ada are not over the limit.
		other := r.start(bob, `ACORN_EAT_MB=70 "$1"`)
		first := r.start(ada, `ACORN_EAT_MB=60 "$1"`)
		r.until("both eat", func() bool {
			u := r.state().Usage
			return len(u) == 2 && slices.IndexFunc(r.list(), func(g *group) bool { return u[g.id].Memory < 50<<20 }) < 0
		})
		// Two programs that are small alone, one hidden from its parent.
		around := r.start(ada, `(ACORN_EAT_MB=230 "$1" &) ; cat`)
		r.until("the note", func() bool { _, ok := r.said(OverMemory); return ok })
		e, _ := r.said(OverMemory)
		if !strings.Contains(e.Text, "Ada needed more than 150 MB of memory") || !strings.Contains(e.Bot, "150 MB") {
			t.Fatalf("event %+v", e)
		}
		// Only the largest was stopped.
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

// id is the ID of the bot with a handle.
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

// A bot must not get out of its slice, raise it, or start something outside.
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
	// Four busy loops for two seconds may use 5% of all processors: 0.1 seconds
	// of each. Three times that is allowed for the start and rough counting.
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
	// Tidying up while still over the limit is allowed.
	if err := os.Truncate(filepath.Join(dir, "b"), 2<<20); err != nil {
		t.Fatal(err)
	}
	again := r.start(dir, `exec cat`)
	r.until("it runs again", func() bool { return r.usage(g).Processes > 0 })
	r.checkDisk(t.Context(), g)
	if !again.lives() {
		t.Fatal("a bot that deletes was stopped")
	}
	// Without the stop, one warning, also over a restart of the server.
	if err := r.SetAll(t.Context(), domain.BotLimits{Disk: mb(3)}); err != nil {
		t.Fatal(err)
	}
	if err := r.setWarned(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	g.warned = false
	r.checkDisk(t.Context(), g)
	g.warned, g.told = false, map[Code]time.Time{} // as after a restart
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

// broken makes the setting for all bots unreadable.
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
	// A store that answers nothing at all: the bot is still known by its folder.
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

// A program that left the group of its command must not outlive the server.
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

// fakeSystemd is a systemd that answers and writes down what it is told.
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
	if err := os.Remove(c.dir(id)); err != nil { // its slices end with systemd
		t.Fatal(err)
	}
	limits("after a new start of systemd", true)
}

// The kernel stopped a program: of a bot over its limit, or because the whole
// machine was full. A bot that was deleted and is back hears nothing of old.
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

// A disk that is full takes no note of who was warned.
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
		g.told = map[Code]time.Time{} // the next look is much later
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
