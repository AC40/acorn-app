// Package diag keeps the last lines of the server log in memory and writes
// them into a text the user can read, save and send: without chats, names,
// addresses and secrets.
package diag

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// keep is how many lines stay in memory.
const keep = 600

// Logs is the log of the running server. The lines still go to where they
// went before; the last ones stay here, too.
type Logs struct {
	level slog.LevelVar

	mu    sync.Mutex
	lines []entry // a ring: the oldest one is at next when it is full
	next  int
}

type entry struct {
	at    time.Time
	level slog.Level
	msg   string
	attrs []slog.Attr
}

// NewLogs writes to w from level on. The logger is the one of the server.
func NewLogs(w io.Writer, level slog.Level) (*Logs, *slog.Logger) {
	l := &Logs{}
	l.level.Set(level)
	return l, slog.New(&handler{logs: l, next: slog.NewTextHandler(w, &slog.HandlerOptions{Level: &l.level})})
}

// Detailed reports whether every small step is written down.
func (l *Logs) Detailed() bool { return l.level.Level() <= slog.LevelDebug }

// SetDetailed changes it at once. A new start of the server forgets it.
func (l *Logs) SetDetailed(on bool) {
	if on {
		l.level.Set(slog.LevelDebug)
	} else {
		l.level.Set(slog.LevelInfo)
	}
}

func (l *Logs) add(e entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.lines) < keep {
		l.lines = append(l.lines, e)
		return
	}
	l.lines[l.next] = e
	l.next = (l.next + 1) % keep
}

// entries are the lines, oldest first.
func (l *Logs) entries() []entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Concat(l.lines[l.next:], l.lines[:l.next])
}

type handler struct {
	logs  *Logs
	next  slog.Handler
	attrs []slog.Attr
	group string
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	attrs := slices.Clone(h.attrs)
	r.Attrs(func(a slog.Attr) bool { attrs = append(attrs, h.named(a)); return true })
	// As text now: a value may change after this call.
	for i, a := range attrs {
		switch v := a.Value.Resolve(); v.Kind() {
		case slog.KindInt64, slog.KindUint64, slog.KindFloat64, slog.KindBool, slog.KindDuration:
			attrs[i].Value = v
		default:
			attrs[i].Value = slog.StringValue(v.String())
		}
	}
	h.logs.add(entry{r.Time, r.Level, r.Message, attrs})
	return h.next.Handle(ctx, r)
}

// named puts the group in front, so that its keys are unknown to the cleaning.
func (h *handler) named(a slog.Attr) slog.Attr {
	if h.group != "" {
		a.Key = h.group + "." + a.Key
	}
	return a
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	n := *h
	n.next, n.attrs = h.next.WithAttrs(as), slices.Clone(h.attrs)
	for _, a := range as {
		n.attrs = append(n.attrs, h.named(a))
	}
	return &n
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	n := *h
	n.next, n.group = h.next.WithGroup(name), h.named(slog.Attr{Key: name}).Key
	return &n
}
