package botlimits

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"acorn/internal/domain"
)

const topSlice = "acornbots.slice"

type cgroups struct {
	run            string
	name           string
	root           string
	knowsOOMPolicy bool
	cpu            bool
}

func newCgroups(dataDir string, limits domain.BotLimits) (*cgroups, error) {
	if goruntime.GOOS != "linux" {
		return nil, errors.New("this system has no cgroups")
	}
	c := &cgroups{run: os.Getenv("XDG_RUNTIME_DIR"), name: "acornbots-" + short(dataDir), knowsOOMPolicy: true}
	if c.run == "" {
		return nil, errors.New("XDG_RUNTIME_DIR is not set")
	}
	if !c.alive() {
		return nil, errors.New("the user has no systemd")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c.stop()
	if err := c.set(ctx, "probe", properties(limits, goruntime.NumCPU())); err != nil {
		return nil, err
	}
	defer func() { _ = c.systemctl(ctx, "stop", c.slice("probe")) }()
	out, err := c.probe(ctx)
	if err != nil {
		c.knowsOOMPolicy = false
		if out, err = c.probe(ctx); err != nil {
			return nil, err
		}
	}
	// 0::/…/acornbots.slice/acornbots-1.slice/acornbots-1-2.slice/run-3.scope
	path, ok := strings.CutPrefix(strings.TrimSpace(out), "0::")
	if !ok || filepath.Base(filepath.Dir(path)) != c.slice("probe") {
		return nil, fmt.Errorf("the command ran in %q", path)
	}
	c.root = filepath.Join("/sys/fs/cgroup", filepath.Dir(filepath.Dir(path)))
	for _, f := range []string{"memory.max", "memory.events", "pids.max"} {
		if _, err := os.Stat(filepath.Join(c.dir("probe"), f)); err != nil {
			return nil, fmt.Errorf("the user's systemd may not limit programs: no %s", f)
		}
	}
	// systemd turns this one on only for a slice that uses it.
	has, _ := os.ReadFile(filepath.Join(c.root, "..", "..", "cgroup.controllers"))
	c.cpu = slices.Contains(strings.Fields(string(has)), "cpu")
	return c, nil
}

func Check() error {
	c, err := newCgroups(fmt.Sprintf("check %d", os.Getpid()), defaultsFor(readMachine("/")))
	if err == nil {
		c.stop()
	}
	return err
}

func (c *cgroups) probe(ctx context.Context) (string, error) {
	name, args := c.command("probe", "/bin/cat", []string{"/proc/self/cgroup"})
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("systemd-run: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func (c *cgroups) alive() bool {
	conn, err := net.DialTimeout("unix", filepath.Join(c.run, "systemd", "private"), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func short(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:6])
}

func (c *cgroups) slice(group string) string { return c.name + "-" + short(group) + ".slice" }
func (c *cgroups) dir(group string) string   { return filepath.Join(c.root, c.slice(group)) }

func (c *cgroups) systemctl(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user", "--quiet", "--no-ask-password"}, args...)...)
	cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+c.run)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

func properties(l domain.BotLimits, processors int) []string {
	or := func(n *int64, unit string) string {
		if n == nil || *n == 0 {
			return "infinity"
		}
		return strconv.FormatInt(*n, 10) + unit
	}
	swap, quota := "infinity", ""
	if l.Memory != nil && *l.Memory > 0 {
		swap = strconv.FormatInt(min(*l.Memory/2, 2*gb), 10)
	}
	if l.CPU != nil && *l.CPU > 0 {
		quota = strconv.FormatInt(*l.CPU*int64(processors), 10) + "%"
	}
	return []string{"MemoryMax=" + or(l.Memory, ""), "MemorySwapMax=" + swap, "TasksMax=" + or(l.Processes, ""), "CPUQuota=" + quota}
}

// set gives a bot's slice its limits. The slice is started for itself, so
// that its counters stay when the last program ends. A systemd that started
// again knows nothing of the slice above either.
func (c *cgroups) set(ctx context.Context, group string, props []string) error {
	if err := c.systemctl(ctx, "set-property", "--runtime", topSlice, "MemoryMax=90%", "CPUWeight=50"); err != nil {
		return err
	}
	if err := c.systemctl(ctx, append([]string{"set-property", "--runtime", c.slice(group)}, props...)...); err != nil {
		return err
	}
	return c.systemctl(ctx, "start", c.slice(group))
}

func (c *cgroups) has(group string) bool {
	_, err := os.Stat(c.dir(group))
	return err == nil
}

const inScope = `echo 500 2>/dev/null >/proc/self/oom_score_adj; exec "$@"`

func (c *cgroups) command(group, path string, args []string) (string, []string) {
	out := []string{"XDG_RUNTIME_DIR=" + c.run, "systemd-run", "--user", "--scope", "--quiet", "--collect", "--no-ask-password",
		"--description=A command of an Acorn bot", "--slice=" + c.slice(group)}
	if c.knowsOOMPolicy {
		out = append(out, "--property=OOMPolicy=continue")
	}
	out = append(out, "--", "/bin/sh", "-c", inScope, "acorn-bot", path)
	return "/usr/bin/env", append(out, args...)
}

type counters struct {
	oom     int64
	killed  int64
	refused int64
}

func (c *cgroups) counters(group string) counters {
	mem := wordsOf(filepath.Join(c.dir(group), "memory.events"))
	return counters{oom: mem.after("oom"), killed: mem.after("oom_kill"), refused: wordsOf(filepath.Join(c.dir(group), "pids.events")).after("max")}
}

func (c *cgroups) usage(group string) Usage {
	number := func(file string) int64 {
		b, _ := os.ReadFile(filepath.Join(c.dir(group), file))
		n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		return n
	}
	u := Usage{Memory: number("memory.current"), Processes: number("pids.current")}
	u.Memory = max(0, u.Memory-wordsOf(filepath.Join(c.dir(group), "memory.stat")).after("file"))
	return u
}

func (c *cgroups) kill(group string) { killCgroup(c.dir(group)) }

func killCgroup(dir string) {
	for range 20 {
		n := 0
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.Name() != "cgroup.procs" {
				return nil
			}
			b, _ := os.ReadFile(p)
			for _, f := range strings.Fields(string(b)) {
				if pid, err := strconv.Atoi(f); err == nil && pid > 1 {
					n++
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
			return nil
		})
		if n == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (c *cgroups) stop() {
	if c.root != "" {
		killCgroup(c.root)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = c.systemctl(ctx, "stop", c.name+".slice")
	// systemd keeps what "set-property" said until the next start of the machine.
	var units []string
	drop, _ := filepath.Glob(filepath.Join(c.run, "systemd", "user.control", c.name+"-*.slice.d"))
	for _, d := range drop {
		units = append(units, strings.TrimSuffix(filepath.Base(d), ".d"))
	}
	if len(units) > 0 {
		_ = c.systemctl(ctx, append([]string{"revert"}, units...)...)
	}
}
