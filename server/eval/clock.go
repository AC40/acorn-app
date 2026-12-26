package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// simClock moves the clock of a test server. Only this process holds the
// pipe to it (simclock/clock.go.txt).
type simClock struct {
	mu   sync.Mutex
	base time.Time // what it showed …
	real time.Time // … at this real moment
	w    *os.File
	acks *bufio.Scanner
	ackR *os.File
}

// Now is the simulated time. It also runs on by itself.
func (c *simClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base.Add(time.Since(c.real))
}

func (c *simClock) set(t time.Time) { c.base, c.real = t, time.Now() }

// To moves the clock forward. A time that has passed already is no move: a
// long turn can take longer than the script thinks.
func (c *simClock) To(t time.Time) error {
	if !t.After(c.Now()) {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.w == nil {
		c.set(t)
		return nil
	}
	if _, err := fmt.Fprintln(c.w, t.Unix()); err != nil {
		return fmt.Errorf("move the clock: %w", err)
	}
	if !c.acks.Scan() {
		return errors.New("the server does not answer the clock")
	}
	c.set(t.Truncate(time.Second))
	return nil
}

// Prepare gives a command of the test server its clock.
func (c *simClock) Prepare(cmd *exec.Cmd, env []string) error {
	cmd.Env = append(append(os.Environ(), env...), fmt.Sprintf("ACORN_SIM_NOW=%d", c.Now().Unix()))
	if len(cmd.Args) < 2 || cmd.Args[1] != "serve" {
		return nil
	}
	c.Drop()
	cr, cw, err := os.Pipe()
	if err != nil {
		return err
	}
	ar, aw, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.ExtraFiles = []*os.File{cr, aw}
	c.mu.Lock()
	c.w, c.ackR, c.acks = cw, ar, bufio.NewScanner(ar)
	c.mu.Unlock()
	return nil
}

// Drop closes the pipes; a server that still runs then ends itself.
func (c *simClock) Drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.w != nil {
		c.w.Close()
		c.ackR.Close()
		c.w = nil
	}
}

// dateShim lets `date` in the assistant's shell tell the simulated time. The
// clocks of other programs there (python, node) stay real; README.md says so.
func (r *monthRun) dateShim() error {
	dir := filepath.Join(r.h.DataDir, "bots", r.bot.Handle, "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "date"), []byte(dateScript), 0o755); err != nil {
		return err
	}
	return r.shimOffset()
}

func (r *monthRun) shimOffset() error {
	return os.WriteFile(filepath.Join(r.h.DataDir, "bots", r.bot.Handle, "bin", ".offset"), []byte(fmt.Sprint(int64(time.Until(r.clock.Now()).Seconds()))), 0o644)
}

const dateScript = `#!/bin/bash
off=$(cat "$(dirname "$0")/.offset" 2>/dev/null || echo 0)
now=$(( $(/usr/bin/date +%s) + off ))
base=$(/usr/bin/date -d "@$now" '+%Y-%m-%d %H:%M:%S')
args=(); given=0
fix() { case "$1" in @*|[0-9][0-9][0-9][0-9]-*|[0-9][0-9][0-9][0-9][0-9]*) echo "$1";; now|"") echo "$base";; *) echo "$1 $base";; esac; } # the other way round, "-1 day" would be read as a time zone
while [ $# -gt 0 ]; do
  case "$1" in
    -d|--date) args+=(-d "$(fix "$2")"); given=1; shift 2;;
    -d*) args+=(-d "$(fix "${1#-d}")"); given=1; shift;;
    --date=*) args+=(-d "$(fix "${1#--date=}")"); given=1; shift;;
    -r|-f|--reference*|--file*) given=1; args+=("$1"); shift;;
    *) args+=("$1"); shift;;
  esac
done
[ $given = 0 ] && args+=(-d "@$now")
exec /usr/bin/date "${args[@]}"
`

// move sets the clock everywhere.
func (r *monthRun) move(t time.Time) error {
	if err := r.clock.To(t); err != nil {
		return err
	}
	return r.shimOffset()
}
