package diag

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"
)

const keep = 600

type Logs struct {
	level slog.LevelVar

	mu    sync.Mutex
	lines []entry
	next  int
}

type entry struct {
	at    time.Time
	level slog.Level
	msg   string
	attrs []slog.Attr
}

func NewLogs(w io.Writer, level slog.Level) (*Logs, *slog.Logger) {
	l := &Logs{}
	l.level.Set(level)
	return l, slog.New(&handler{logs: l, next: slog.NewTextHandler(w, &slog.HandlerOptions{Level: &l.level})})
}

func (l *Logs) Detailed() bool { return l.level.Level() <= slog.LevelDebug }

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
