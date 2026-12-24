package simclock

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(bin string, env []string, args ...string) (string, int) {
	c := exec.Command(bin, args...)
	c.Env = append(os.Environ(), env...)
	b, _ := c.CombinedOutput()
	return string(b), c.ProcessState.ExitCode()
}

// TestClock builds the test server and proves two things: its clock moves
// when, and only when, its parent says so; and it refuses to be the live one.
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
	home, _ := os.UserHomeDir()
	link := filepath.Join(dir, "link")
	_ = os.Symlink(filepath.Join(home, ".acorn"), link)
	data := filepath.Join(dir, "data")
	for _, x := range []struct {
		env  []string
		args []string
	}{
		{nil, []string{"serve", "--data", data, "--addr", "127.0.0.1:7835"}},
		{sim, []string{"serve", "--data", data, "--addr", "127.0.0.1:7835"}}, // no pipe
		{sim, []string{"serve", "--data", data, "--addr", "127.0.0.1:7777"}},
		{sim, []string{"serve", "--data", data}},
		{sim, []string{"serve", "--addr", "127.0.0.1:7835"}},
		{sim, []string{"serve", "--data", filepath.Join(home, ".acorn"), "--addr", "127.0.0.1:7835"}},
		{sim, []string{"serve", "--data=" + filepath.Join(home, ".acorn", "x"), "--addr", "127.0.0.1:7835"}},
		{sim, []string{"serve", "--data", link, "--addr", "127.0.0.1:7835"}},
		{sim, []string{"restore", "--data", data}},
	} {
		if out, code := run(bin, x.env, x.args...); code != 3 || !strings.Contains(out, "test build") {
			t.Errorf("%v %v: not refused (exit %d): %s", x.env, x.args, code, out)
		}
	}
	if out, code := run(bin, sim, "setup", "--data", data, "--addr", "127.0.0.1:7835", "--name", "clock test", "--no-pair-code"); code != 0 {
		t.Fatalf("setup: %s", out)
	}
	cr, cw, _ := os.Pipe()
	ar, aw, _ := os.Pipe()
	c := exec.Command(bin, "serve", "--data", data, "--addr", "127.0.0.1:7835")
	c.Env = append(os.Environ(), sim...)
	c.ExtraFiles = []*os.File{cr, aw}
	var log bytes.Buffer
	c.Stdout, c.Stderr = &log, &log
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	cr.Close()
	aw.Close()
	date := func() time.Time {
		for i := 0; i < 50; i++ {
			resp, err := http.Get("http://127.0.0.1:7835/api/info")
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
	cw.Close() // the harness is gone
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case <-done:
	case <-time.After(25 * time.Second):
		_ = c.Process.Kill()
		t.Error("the server goes on without its harness")
	}
}

// A normal build must hold nothing of this.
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
