package voice

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
)

const maxLog = 5 << 20

type logFile struct {
	path string
	log  *slog.Logger

	mu     sync.Mutex
	f      *os.File
	size   int64
	failed bool
}

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.makeRoom(int64(len(p)))
	if err == nil {
		var n int
		n, err = l.f.Write(p)
		l.size += int64(n)
	}
	if err != nil && !l.failed {
		l.failed = true
		l.log.Warn("voice: cannot write the log", "file", l.path, "err", err)
	}
	return len(p), nil
}

func (l *logFile) makeRoom(n int64) error {
	if l.f != nil && l.size+n <= maxLog {
		return nil
	}
	l.close()
	if st, err := os.Stat(l.path); err == nil && st.Size()+n > maxLog {
		if err := os.Rename(l.path, l.path+".1"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, st.Size()
	return nil
}

func (l *logFile) close() {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

func (l *logFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.close()
	return nil
}

type tailWriter struct {
	b   []byte
	max int
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	t.b = t.b[max(0, len(t.b)-t.max):]
	return len(p), nil
}

func (t *tailWriter) explain(err error) error {
	said := strings.TrimSpace(string(t.b))
	if said == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, said[strings.LastIndexByte(said, '\n')+1:])
}
