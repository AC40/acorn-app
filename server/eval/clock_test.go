package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/eval/acornclient"
	"acorn/eval/month"
	"acorn/internal/domain"
)

// A test server that crashes must stop the run with an error. The clock waits
// for the answer of the server, so without that error the run would hang.
func TestClockOfADeadServerIsAnError(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer api.Close()
	dir := t.TempDir()
	server := filepath.Join(dir, "acorn")
	// It answers the clock once, and is gone.
	if err := os.WriteFile(server, []byte("#!/bin/sh\nread at <&3; echo $at >&4\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &simClock{}
	start := time.Date(2031, 3, 3, 9, 0, 0, 0, time.UTC)
	c.set(start)
	h := &Harness{Acorn: server, DataDir: dir, OutDir: dir, Client: &acornclient.Client{Base: api.URL, HC: api.Client()},
		Prepare: func(cmd *exec.Cmd) error { return c.Prepare(cmd, nil) }}
	if err := h.StartServer(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer h.StopServer()
	if err := c.To(start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if now := c.Now(); now.Before(start.Add(time.Hour)) || now.After(start.Add(time.Hour+time.Minute)) {
		t.Fatalf("the clock shows %s", now)
	}
	got := make(chan error, 1)
	go func() { got <- c.To(start.Add(2 * time.Hour)) }()
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("a dead server moved its clock")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the clock still waits for a server that is gone")
	}
	c.Drop()
}

func TestClockNeverGoesBack(t *testing.T) {
	c := &simClock{}
	start := time.Date(2031, 3, 3, 9, 0, 0, 0, time.UTC)
	c.set(start)
	if err := c.To(start.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c.Now().Before(start) {
		t.Fatalf("the clock shows %s", c.Now())
	}
}

// The shell of the assistant must live in the same month as its server.
func TestDateInTheShellTellsTheSimulatedTime(t *testing.T) {
	zone := time.UTC
	r := &monthRun{S: &month.Script{Zone: zone}, zone: zone, clock: &simClock{}, h: &Harness{DataDir: t.TempDir()}, bot: domain.Bot{Handle: "ada"}}
	r.clock.set(time.Date(2031, 3, 3, 9, 0, 30, 0, zone))
	if err := r.dateShim(); err != nil {
		t.Fatal(err)
	}
	if err := r.move(time.Date(2031, 3, 4, 15, 10, 30, 0, zone)); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ args, want string }{
		{"+%F %H:%M", "2031-03-04 15:10"},
		{"-d|tomorrow|+%F", "2031-03-05"},
		{"--date=-1 day|+%F", "2031-03-03"},
		{"-d|+2 hours|+%F %H:%M", "2031-03-04 17:10"},
		{"-d|2030-01-02|+%F", "2030-01-02"},
	} {
		cmd := exec.Command(filepath.Join(r.h.DataDir, "bots", "ada", "bin", "date"), strings.Split(x.args, "|")...)
		cmd.Env = append(os.Environ(), "TZ=UTC")
		out, err := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != x.want {
			t.Errorf("date %s: %q %v, want %q", x.args, got, err, x.want)
		}
	}
}

func TestDateThatCannotBeWrittenIsAnError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := &monthRun{clock: &simClock{}, h: &Harness{DataDir: file}, bot: domain.Bot{Handle: "ada"}}
	if r.dateShim() == nil {
		t.Error("the shell would tell the real day, and nobody hears of it")
	}
}
