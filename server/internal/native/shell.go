package native

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"acorn/internal/acp"
)

// cutBuffer keeps the head and the tail of what a command writes, as clip
// does, without ever holding all of it.
type cutBuffer struct {
	mu   sync.Mutex
	head []byte
	tail []byte
	n    int
}

const halfOutput = maxToolOutput / 2

func (b *cutBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	size := len(p)
	b.n += size
	if room := halfOutput - len(b.head); room > 0 {
		k := min(room, len(p))
		b.head = append(b.head, p[:k]...)
		p = p[k:]
	}
	if len(p) > halfOutput {
		p = p[len(p)-halfOutput:]
	}
	b.tail = append(b.tail, p...)
	if len(b.tail) > 4*halfOutput {
		b.tail = append(b.tail[:0:0], b.tail[len(b.tail)-halfOutput:]...)
	}
	return size, nil
}

func (b *cutBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	tail := b.tail
	if len(tail) > halfOutput {
		tail = tail[len(tail)-halfOutput:]
	}
	if b.n <= maxToolOutput {
		return string(b.head) + string(tail)
	}
	return string(b.head) + fmt.Sprintf("\n\n[… %d characters cut …]\n\n", b.n-maxToolOutput) + string(tail)
}

// shell runs a command line until it ends, the time is over or ctx is done.
func (b builtins) shell(ctx context.Context, command string, timeout time.Duration) toolResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := b.sh.Command(ctx, acp.Bash(), command)
	out := &cutBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	text := out.String()
	var exit *exec.ExitError
	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		if strings.TrimSpace(text) == "" {
			text = "(no output, exit code 0)"
		}
		return toolResult{Text: text}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return failed(text + "\n[command timed out]")
	case ctx.Err() != nil:
		return failed(text + "\n[command cancelled]")
	case errors.As(err, &exit):
		return failed(fmt.Sprintf("%s\n[exit code %d]", text, exit.ExitCode()))
	}
	return failure(err) // it did not start
}
