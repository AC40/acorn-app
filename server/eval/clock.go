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
date=/usr/bin/date; [ -x $date ] || date=/bin/date
off=$(cat "$(dirname "$0")/.offset" 2>/dev/null || echo 0)
now=$(( $($date +%s) + off ))
gnu=1; $date --version >/dev/null 2>&1 || gnu=0
seconds() {
  local t=$1 sign n unit moves=()
  case "$t" in
    @*) echo "${t#@}"; return;;
    [0-9][0-9][0-9][0-9]-*)
      t=${t/T/ }
      case ${#t} in 10) t="$t 00:00:00";; 16) t="$t:00";; esac
      $date -j -f '%Y-%m-%d %H:%M:%S' "$t" +%s; return;;
  esac
  set -f; set -- $t
  while [ $# -gt 0 ]; do
    case "$1" in
      now|today) shift; continue;;
      tomorrow) moves+=(-v+1d); shift; continue;;
      yesterday) moves+=(-v-1d); shift; continue;;
      next) sign=+ n=1;;
      last) sign=- n=1;;
      *) n=${1#[+-]}; sign=+; [ "${1#-}" = "$1" ] || sign=-;;
    esac
    case "$n" in ""|*[!0-9]*) echo "date: invalid date '$t'" >&2; return 1;; esac
    case "$2" in
      sec*) unit=S;; min*) unit=M;; hour*) unit=H;; day*) unit=d;; week*) unit=w;; month*) unit=m;; year*) unit=y;;
      *) echo "date: invalid date '$t'" >&2; return 1;;
    esac
    shift 2
    [ "$1" != ago ] || { shift; [ $sign = + ] && sign=- || sign=+; }
    moves+=("-v$sign$n$unit")
  done
  $date -r "$now" ${moves[@]+"${moves[@]}"} +%s
}
[ $gnu = 0 ] || base=$($date -d "@$now" '+%Y-%m-%d %H:%M:%S')
args=(); when=(); given=0
at() { if [ $gnu = 1 ]; then when=(-d "$(fix "$1")"); else local s; s=$(seconds "$1") || exit 1; when=(-r "$s"); fi; }
fix() { case "$1" in @*|[0-9][0-9][0-9][0-9]-*|[0-9][0-9][0-9][0-9][0-9]*) echo "$1";; now|"") echo "$base";; *) echo "$1 $base";; esac; } # the other way round, "-1 day" would be read as a time zone
while [ $# -gt 0 ]; do
  case "$1" in
    -d|--date) at "$2"; given=1; shift 2;;
    -d*) at "${1#-d}"; given=1; shift;;
    --date=*) at "${1#--date=}"; given=1; shift;;
    -r|-f|--reference*|--file*) given=1; args+=("$1"); shift;;
    *) args+=("$1"); shift;;
  esac
done
[ $given = 1 ] || at "@$now"
exec $date ${when[@]+"${when[@]}"} ${args[@]+"${args[@]}"}
`

func (r *monthRun) move(t time.Time) error {
	if err := r.clock.To(t); err != nil {
		return err
	}
	return r.shimOffset()
}
