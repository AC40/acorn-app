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

type simClock struct {
	mu   sync.Mutex
	base time.Time
	real time.Time
	w    *os.File
	acks *bufio.Scanner
	ackR *os.File
}

func (c *simClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base.Add(time.Since(c.real))
}

func (c *simClock) set(t time.Time) { c.base, c.real = t, time.Now() }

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

func (c *simClock) Drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.w != nil {
		c.w.Close()
		c.ackR.Close()
		c.w = nil
	}
}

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

func (r *monthRun) move(t time.Time) error {
	if err := r.clock.To(t); err != nil {
		return err
	}
	return r.shimOffset()
}
