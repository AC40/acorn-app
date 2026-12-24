package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"acorn/internal/runtime"
)

// DefaultOutputLimit is the terminal output kept when the agent gives none.
const DefaultOutputLimit = 1 << 20

// Terminals runs commands for the agent (terminal/* methods).
type Terminals struct {
	Dir string   // default cwd
	Env []string // base environment
	// Wrap runs terminals in the bot's sandbox (nil = no sandbox).
	Wrap runtime.WrapFunc
	// MaxTerminals caps concurrent terminals (default 16).
	MaxTerminals int

	mu    sync.Mutex
	terms map[string]*terminal
	seq   atomic.Int64
}

type terminal struct {
	cmd       *exec.Cmd
	limit     int
	mu        sync.Mutex
	buf       []byte
	truncated bool
	done      chan struct{}
	exitCode  *int
	signal    *string
}

func (t *terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.limit {
		cut := len(t.buf) - t.limit
		// Keep the cut on a UTF-8 character boundary.
		for cut < len(t.buf) && !utf8.RuneStart(t.buf[cut]) {
			cut++
		}
		t.buf = append([]byte(nil), t.buf[cut:]...)
		t.truncated = true
	}
	return len(p), nil
}

func (t *terminal) status() *TerminalExitStatus {
	select {
	case <-t.done:
		return &TerminalExitStatus{ExitCode: t.exitCode, Signal: t.signal}
	default:
		return nil
	}
}

// Create starts a command.
func (ts *Terminals) Create(req CreateTerminalRequest) (string, error) {
	ts.mu.Lock()
	if ts.terms == nil {
		ts.terms = map[string]*terminal{}
	}
	max := ts.MaxTerminals
	if max == 0 {
		max = 16
	}
	if len(ts.terms) >= max {
		ts.mu.Unlock()
		return "", &RPCError{Code: CodeInternalError, Message: "too many open terminals; release some first"}
	}
	ts.mu.Unlock()

	name, args := req.Command, req.Args
	if len(args) == 0 && strings.ContainsAny(name, " \t|&;<>$`\"'()") {
		// A whole shell line in "command".
		name, args = "/bin/sh", []string{"-c", req.Command}
	}
	name, args = ts.Wrap.Apply(name, args)
	cmd := exec.Command(name, args...)
	cmd.Dir = ts.Dir
	if req.Cwd != nil && *req.Cwd != "" {
		cmd.Dir = *req.Cwd
	}
	env := append([]string(nil), ts.Env...)
	for _, e := range req.Env {
		env = append(env, e.Name+"="+e.Value)
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	limit := DefaultOutputLimit
	if req.OutputByteLimit != nil && *req.OutputByteLimit > 0 {
		limit = int(*req.OutputByteLimit)
	}
	t := &terminal{cmd: cmd, limit: limit, done: make(chan struct{})}
	cmd.Stdout = t
	cmd.Stderr = t
	cmd.Stdin = nil
	if err := cmd.Start(); err != nil {
		return "", &RPCError{Code: CodeInternalError, Message: fmt.Sprintf("could not start %q: %v", req.Command, err)}
	}
	go func() {
		err := cmd.Wait()
		var code *int
		var sig *string
		if ps := cmd.ProcessState; ps != nil {
			if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				s := ws.Signal().String()
				sig = &s
			} else {
				c := ps.ExitCode()
				code = &c
			}
		} else if err != nil {
			c := -1
			code = &c
		}
		t.mu.Lock()
		t.exitCode, t.signal = code, sig
		t.mu.Unlock()
		close(t.done)
	}()
	id := fmt.Sprintf("term-%d", ts.seq.Add(1))
	ts.mu.Lock()
	ts.terms[id] = t
	ts.mu.Unlock()
	return id, nil
}

func (ts *Terminals) get(id string) (*terminal, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	t := ts.terms[id]
	if t == nil {
		return nil, &RPCError{Code: CodeNotFound, Message: "unknown terminal " + id}
	}
	return t, nil
}

// Output returns the current output.
func (ts *Terminals) Output(id string) (TerminalOutputResponse, error) {
	t, err := ts.get(id)
	if err != nil {
		return TerminalOutputResponse{}, err
	}
	st := t.status()
	t.mu.Lock()
	defer t.mu.Unlock()
	return TerminalOutputResponse{Output: string(t.buf), Truncated: t.truncated, ExitStatus: st}, nil
}

// Wait blocks until the command exits.
func (ts *Terminals) Wait(ctx context.Context, id string) (TerminalExitStatus, error) {
	t, err := ts.get(id)
	if err != nil {
		return TerminalExitStatus{}, err
	}
	select {
	case <-t.done:
		return *t.status(), nil
	case <-ctx.Done():
		return TerminalExitStatus{}, ctx.Err()
	}
}

func (t *terminal) kill() {
	if t.cmd.Process == nil {
		return
	}
	select {
	case <-t.done:
		return
	default:
	}
	pgid := t.cmd.Process.Pid
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		_ = t.cmd.Process.Signal(os.Kill)
	}
}

// Kill stops the command but keeps the terminal for output reads.
func (ts *Terminals) Kill(id string) error {
	t, err := ts.get(id)
	if err != nil {
		return err
	}
	t.kill()
	return nil
}

// Release kills the command and forgets the terminal.
func (ts *Terminals) Release(id string) error {
	t, err := ts.get(id)
	if err != nil {
		return err
	}
	t.kill()
	ts.mu.Lock()
	delete(ts.terms, id)
	ts.mu.Unlock()
	return nil
}

// OutputText returns the output of a terminal for display ("" if unknown).
func (ts *Terminals) OutputText(id string) string {
	t, err := ts.get(id)
	if err != nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// CloseAll kills every terminal.
func (ts *Terminals) CloseAll() {
	ts.mu.Lock()
	all := ts.terms
	ts.terms = map[string]*terminal{}
	ts.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range all {
		wg.Add(1)
		go func(t *terminal) { defer wg.Done(); t.kill() }(t)
	}
	wg.Wait()
}

var errNoSession = errors.New("acp: no session")
