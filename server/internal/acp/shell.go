package acp

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"

	"acorn/internal/runtime"
)

type Shell struct {
	Dir  string
	Env  []string
	Wrap runtime.WrapFunc
}

func ShellOf(cfg runtime.SessionConfig) Shell {
	return Shell{Dir: cfg.WorkDir, Env: BuildEnv(os.Environ(), cfg.Env), Wrap: cfg.Wrap}
}

func Bash() string {
	const bash = "/bin/bash"
	if _, err := os.Stat(bash); err != nil {
		return "/bin/sh"
	}
	return bash
}

func (s Shell) Command(ctx context.Context, program, line string) *exec.Cmd {
	name, args := s.Wrap.Apply(program, []string{"-c", line})
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = s.Dir, s.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
