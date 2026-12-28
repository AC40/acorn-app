package simclock

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func command(t *testing.T, bin, home string, env []string, args ...string) (c *exec.Cmd, clock, acks *os.File) {
	t.Helper()
	cr, cw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	ar, aw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c = exec.Command(bin, args...)
	c.Env = append(append(os.Environ(), "HOME="+home), env...)
	c.ExtraFiles = []*os.File{cr, aw}
	t.Cleanup(func() {
		for _, f := range []*os.File{cr, cw, ar, aw} {
			f.Close()
		}
	})
	return c, cw, ar
}

func TestClock(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a server")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "acorn")
	if err := Build("../../..", bin); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 3, 1, 6, 0, 0, 0, time.UTC)
	sim := []string{fmt.Sprintf("ACORN_SIM_NOW=%d", now.Unix()), "TZ=Europe/Berlin"}
	home := filepath.Join(dir, "home")
	live, link, data := filepath.Join(home, ".acorn"), filepath.Join(dir, "link"), filepath.Join(dir, "data")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(live, link); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()

	for _, x := range []struct {
		name string
		env  []string
		pipe bool
		args []string
		want string
	}{
		{"no start time", nil, true, []string{"serve", "--data", data, "--addr", addr}, "ACORN_SIM_NOW is missing"},
		{"no pipe", sim, false, []string{"serve", "--data", data, "--addr", addr}, "the clock pipe is missing"},
		{"the live port", sim, true, []string{"serve", "--data", data, "--addr", "127.0.0.1:7777"}, "not port 7777"},
		{"no address", sim, true, []string{"serve", "--data", data}, "give --addr"},
		{"no folder", sim, true, []string{"serve", "--addr", addr}, "give --data"},
		{"the live folder", sim, true, []string{"serve", "--data", live, "--addr", addr}, "never opens the live data folder"},
		{"in the live folder", sim, true, []string{"serve", "--data=" + filepath.Join(live, "x"), "--addr", addr}, "never opens the live data folder"},
		{"a link to the live folder", sim, true, []string{"serve", "--data", link, "--addr", addr}, "never opens the live data folder"},
		{"restore", sim, true, []string{"restore", "--data", data}, "has no restore"},
		{"backup", sim, true, []string{"backup", "--data", data}, "has no backup"},
	} {
		c, _, _ := command(t, bin, home, x.env, x.args...)
		if !x.pipe {
			c.ExtraFiles = nil
		}
		var out bytes.Buffer
		c.Stdout, c.Stderr = &out, &out
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		kill := time.AfterFunc(20*time.Second, func() { _ = c.Process.Kill() })
		_ = c.Wait()
		kill.Stop()
		if code := c.ProcessState.ExitCode(); code != 3 || !strings.Contains(out.String(), "test build") || !strings.Contains(out.String(), x.want) {
			t.Errorf("%s: exit %d, want 3 and %q: %s", x.name, code, x.want, out.String())
		}
	}
	setup, _, _ := command(t, bin, home, sim, "setup", "--data", data, "--addr", addr, "--name", "clock test", "--no-pair-code")
	if out, err := setup.CombinedOutput(); err != nil {
		t.Fatalf("setup: %v %s", err, out)
	}
	c, cw, ar := command(t, bin, home, sim, "serve", "--data", data, "--addr", addr)
	var log bytes.Buffer
	c.Stdout, c.Stderr = &log, &log
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill() })
	for _, f := range c.ExtraFiles {
		f.Close()
	}
	date := func() time.Time {
		for i := 0; i < 50; i++ {
			resp, err := http.Get("http://" + addr + "/api/info")
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				d, _ := http.ParseTime(resp.Header.Get("Date"))
				return d
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("no answer: %s", log.String())
		return time.Time{}
	}
	if d := date().Sub(now).Abs(); d > 30*time.Second {
		t.Errorf("the server starts %s away from the wanted time", d)
	}
	acks := bufio.NewScanner(ar)
	for _, h := range []int{1, 30, 700} {
		to := now.Add(time.Duration(h) * time.Hour)
		fmt.Fprintln(cw, to.Unix())
		if !acks.Scan() || acks.Text() != fmt.Sprint(to.Unix()) {
			t.Fatalf("no answer from the clock: %q", acks.Text())
		}
		if d := date().Sub(to).Abs(); d > 5*time.Second {
			t.Errorf("moved to %s, but it is %s away", to, d)
		}
	}
	cw.Close()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case <-done:
	case <-time.After(25 * time.Second):
		_ = c.Process.Kill()
		t.Error("the server goes on without its harness")
	}
}

func TestNormalBuildHasNoClock(t *testing.T) {
	if testing.Short() {
		t.Skip("lists the packages")
	}
	c := exec.Command("go", "list", "-deps", "-json=ImportPath,GoFiles", "./cmd/acorn")
	c.Dir = "../../.."
	out, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p struct {
			ImportPath string
			GoFiles    []string
		}
		if dec.Decode(&p) != nil {
			break
		}
		if strings.Contains(p.ImportPath, "eval/month") || strings.Contains(strings.Join(p.GoFiles, " "), "simclock") {
			t.Errorf("the product depends on %s", p.ImportPath)
		}
	}
}

func TestBotsOfASimulatedMonthStayOffTheRealClaudeAccount(t *testing.T) {
	b, err := os.ReadFile("../../../internal/agents/profiles.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), realAccountFence); n != 1 {
		t.Errorf("profiles.go has the fence %d times, want 1", n)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "internal", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"tools": claudeTools`, `"disallowedTools": claudeAccountTools`} {
		if err := os.WriteFile(filepath.Join(dir, "internal", "agents", "profiles.go"), []byte(strings.Replace(string(b), part, "", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := Build(dir, filepath.Join(dir, "acorn")); err == nil || !strings.Contains(err.Error(), "real Claude account") {
			t.Errorf("a version without %s: %v", part, err)
		}
	}
}
