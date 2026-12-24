package voice

import (
	"context"
	"io"
	"log/slog"
	"os"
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
	// cmd builds the command for each start (nil: do not start).
	cmd func() *exec.Cmd
	out io.Writer

	mu        sync.Mutex
	running   bool
	lastError string
	started   time.Time
	cur       *exec.Cmd
	restart   chan struct{}
}

func (p *process) state() (running bool, lastError string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running, p.lastError
}

// kick stops the running process; the loop starts it again at once.
func (p *process) kick() {
	p.mu.Lock()
	c := p.cur
	p.mu.Unlock()
	if c != nil && c.Process != nil {
		_ = c.Process.Signal(syscall.SIGTERM)
	}
	select {
	case p.restart <- struct{}{}:
	default:
	}
}

func (p *process) run(ctx context.Context) {
	p.restart = make(chan struct{}, 1)
	backoff := time.Second
	for ctx.Err() == nil {
		c := p.cmd()
		if c == nil {
			select {
			case <-ctx.Done():
				return
			case <-p.restart:
			case <-time.After(5 * time.Second):
			}
			continue
		}
		c.Stdout, c.Stderr = p.out, p.out
		c.SysProcAttr = procAttr()
		c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
		c.WaitDelay = 10 * time.Second
		start := time.Now()
		if err := c.Start(); err != nil {
			p.set(false, err.Error(), nil)
			p.log.Warn("voice: cannot start "+p.name, "err", err)
		} else {
			p.set(true, "", c)
			err := c.Wait()
			msg := "stopped"
			if err != nil {
				msg = err.Error()
			}
			p.set(false, msg, nil)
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
		case <-p.restart:
			backoff = time.Second
		case <-time.After(backoff):
			backoff = min(backoff*2, time.Minute)
		}
	}
}

func (p *process) set(running bool, lastError string, c *exec.Cmd) {
	p.mu.Lock()
	p.running, p.lastError, p.cur = running, lastError, c
	if running {
		p.started = time.Now()
	}
	p.mu.Unlock()
}

// logFile opens (appends to) a log file, cutting it when it grows past 5 MB.
func logFile(path string) io.Writer {
	if st, err := os.Stat(path); err == nil && st.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return io.Discard
	}
	return f
}
