package acp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"acorn/internal/runtime"
)

// Agents run shell commands themselves; the protocol does not say with which
// process. findCommand looks for it below the agent's own process: a shell
// with "-c" and the command's text, started after the call. (Processes in a
// bot's sandbox are normal processes seen from the server.)

type process struct {
	pid, ppid int
	args      []string
	started   time.Time
	tree      []process // with all that it started, itself first
}

// processes lists what runs on this machine; tests replace it.
var processes = listProcesses

func findCommand(agentPID int, command string, since time.Time) (process, error) {
	want := lettersOf(command)
	if want == "" {
		return process{}, runtime.ErrUnsupported
	}
	all, err := processes()
	if err != nil {
		return process{}, runtime.ErrUnsupported
	}
	kids := map[int][]process{}
	for _, p := range all {
		kids[p.ppid] = append(kids[p.ppid], p)
	}
	var best *process
	var look func(pid, depth int)
	look = func(pid, depth int) {
		if depth > 40 {
			return
		}
		for _, p := range kids[pid] {
			if p.pid == pid {
				continue
			}
			// The clocks of the two sides may differ by a little.
			if p.started.After(since.Add(-2*time.Second)) && strings.Contains(lettersOf(shellScript(p.args)), want) {
				if best == nil || p.started.Sub(since).Abs() < best.started.Sub(since).Abs() {
					q := p
					best = &q
				}
				continue // what it started belongs to it
			}
			look(p.pid, depth+1)
		}
	}
	look(agentPID, 0)
	if best == nil {
		return process{}, runtime.ErrNotRunning
	}
	best.tree = treeOf(*best, kids, 0)
	return *best, nil
}

func treeOf(p process, kids map[int][]process, depth int) []process {
	out := []process{p}
	if depth < 40 {
		for _, k := range kids[p.pid] {
			if k.pid != p.pid {
				out = append(out, treeOf(k, kids, depth+1)...)
			}
		}
	}
	return out
}

// shellScript is the script of `sh -c script …`, "" for anything else. An
// agent's own process is never one, whatever its arguments say.
func shellScript(args []string) string {
	if len(args) < 3 {
		return ""
	}
	switch strings.TrimPrefix(filepath.Base(args[0]), "-") {
	case "bash", "sh", "zsh", "dash", "ksh", "fish":
	default:
		return ""
	}
	for i, a := range args[1:] {
		if !strings.HasPrefix(a, "-") {
			return ""
		}
		if !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
			return strings.Join(args[i+2:], " ")
		}
	}
	return ""
}

// lettersOf drops all but letters and digits: agents quote and wrap the
// command in their own way.
func lettersOf(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127 {
			return r
		}
		return -1
	}, s)
}

// stop ends the process and all it started: politely, then for sure.
func (p process) stop(ctx context.Context) error {
	for _, q := range p.tree {
		_ = syscall.Kill(q.pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if !slices.ContainsFunc(p.tree, alive) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Whoever is left: also what was started meanwhile. A number that went to
	// another process has another start time.
	now, err := processes()
	if err != nil {
		return nil
	}
	kids := map[int][]process{}
	for _, q := range now {
		kids[q.ppid] = append(kids[q.ppid], q)
	}
	for _, q := range now {
		if slices.ContainsFunc(p.tree, func(o process) bool { return o.pid == q.pid && o.started.Sub(q.started).Abs() < 2*time.Second }) {
			for _, k := range treeOf(q, kids, 0) {
				_ = syscall.Kill(k.pid, syscall.SIGKILL)
			}
		}
	}
	return nil
}

func alive(p process) bool { return syscall.Kill(p.pid, 0) == nil }

func listProcesses() ([]process, error) {
	if goruntime.GOOS == "linux" {
		return procProcesses()
	}
	return psProcesses()
}

// clockTick is USER_HZ, 100 on every Linux that Go runs on.
const clockTick = 100

func procProcesses() ([]process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	up, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return nil, err
	}
	secs, _, _ := strings.Cut(string(up), " ")
	uptime, err := strconv.ParseFloat(secs, 64)
	if err != nil {
		return nil, err
	}
	boot := time.Now().Add(-time.Duration(uptime * float64(time.Second)))
	var out []process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (name) state ppid … : the name may hold anything, also ")".
		i := strings.LastIndexByte(string(stat), ')')
		f := strings.Fields(string(stat[i+1:]))
		if i < 0 || len(f) < 20 || f[0] == "Z" {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		ticks, _ := strconv.ParseInt(f[19], 10, 64)
		cmdline, _ := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		out = append(out, process{pid: pid, ppid: ppid, started: boot.Add(time.Duration(ticks) * time.Second / clockTick),
			args: strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")})
	}
	return out, nil
}

// psProcesses is for a server on a Mac. ps joins the arguments with spaces;
// that is enough for "bash -c command".
func psProcesses() ([]process, error) {
	b, err := exec.Command("ps", "-axww", "-o", "pid=,ppid=,etime=,command=").Output()
	if err != nil {
		return nil, err
	}
	var out []process
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, process{pid: pid, ppid: ppid, started: time.Now().Add(-elapsed(f[2])), args: f[3:]})
	}
	return out, nil
}

// elapsed reads the etime of ps: [[days-]hours:]minutes:seconds.
func elapsed(s string) time.Duration {
	days, rest, ok := strings.Cut(s, "-")
	if !ok {
		days, rest = "0", s
	}
	d, _ := strconv.Atoi(days)
	total := time.Duration(d) * 24 * time.Hour
	parts := strings.Split(rest, ":")
	unit := time.Second
	for i := len(parts) - 1; i >= 0; i-- {
		n, _ := strconv.Atoi(parts[i])
		total += time.Duration(n) * unit
		unit *= 60
	}
	return total
}
