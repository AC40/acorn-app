package acp

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"

	"acorn/internal/runtime"
)

// Shell runs command lines as a bot runs them: in its home, with its
// environment and inside its sandbox.
type Shell struct {
	Dir  string
	Env  []string // the full environment
	Wrap runtime.WrapFunc
}

// ShellOf is the shell of a session.
func ShellOf(cfg runtime.SessionConfig) Shell {
	return Shell{Dir: cfg.WorkDir, Env: BuildEnv(os.Environ(), cfg.Env), Wrap: cfg.Wrap}
}

// Bash is the program for the lines that a bot writes: bash, or sh where there
// is none.
func Bash() string {
	const bash = "/bin/bash"
	if _, err := os.Stat(bash); err != nil {
		return "/bin/sh"
	}
	return bash
}

// Command is a line for program (Bash or another sh). It runs in a process
// group of its own, so that the end of ctx reaches what the line has started.
func (s Shell) Command(ctx context.Context, program, line string) *exec.Cmd {
	name, args := s.Wrap.Apply(program, []string{"-c", line})
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = s.Dir, s.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A program that left the group (setsid) can hold the output open.
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
