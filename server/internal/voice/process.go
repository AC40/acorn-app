package voice

import (
	"context"
	"io"
	"log/slog"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// process keeps one child process running: it restarts it after a crash,
// waiting longer after each quick failure (1 s … 1 min).
type process struct {
	name string
	log  *slog.Logger
	cmd  func() *exec.Cmd // builds the command for each start
	out  io.WriteCloser   // takes its output; closed when run ends

	mu        sync.Mutex
	running   bool
	lastError string
}

func (p *process) state() (running bool, lastError string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running, p.lastError
}

func (p *process) set(running bool, lastError string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.running, p.lastError = running, lastError
}

func (p *process) run(ctx context.Context) {
	defer p.out.Close()
	backoff := time.Second
	for ctx.Err() == nil {
		c := p.cmd()
		c.Stdout, c.Stderr = p.out, p.out
		c.SysProcAttr = procAttr()
		c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
		c.WaitDelay = 10 * time.Second
		start := time.Now()
		if err := c.Start(); err != nil {
			p.set(false, err.Error())
			p.log.Warn("voice: cannot start "+p.name, "err", err)
		} else {
			p.set(true, "")
			msg := "stopped"
			if err := c.Wait(); err != nil {
				msg = err.Error()
			}
			p.set(false, msg)
			if ctx.Err() != nil {
				return
			}
			p.log.Warn("voice: "+p.name+" stopped", "err", msg)
			if time.Since(start) > 2*time.Minute {
				backoff = time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			backoff = min(backoff*2, time.Minute)
		}
	}
}
