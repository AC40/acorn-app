package usage

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"sort"
	"sync"
	"time"

	"acorn/internal/deps"
	"acorn/internal/runtime"
)

type Window struct {
	ID            string     `json:"id"`
	Label         string     `json:"label"`
	Kind          string     `json:"kind"`
	UsedPercent   float64    `json:"usedPercent"`
	ResetsAt      *time.Time `json:"resetsAt"`
	WindowMinutes int        `json:"windowMinutes,omitempty"`
}

type Balance struct {
	Currency  string   `json:"currency"`
	Remaining *float64 `json:"remaining"`
	Limit     *float64 `json:"limit"`
	Used      *float64 `json:"used"`
	Label     string   `json:"label"`
}

type Limits struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Kind          runtime.BrainKind `json:"kind"`
	Status        string            `json:"status"`
	Plan          *string           `json:"plan"`
	Windows       []Window          `json:"windows"`
	Balances      []Balance         `json:"balances"`
	Error         *string           `json:"error"`
	Hint          *string           `json:"hint"`
	CheckedAt     *time.Time        `json:"checkedAt"`
	MonthSpendUSD *float64          `json:"monthSpendUsd"`
}

type Source struct {
	ID, Name    string
	Kind        runtime.BrainKind
	Read        func(ctx context.Context) (Limits, error)
	NotReported string
}

type LimitsDeps struct {
	Sources    func(ctx context.Context) []Source
	OnChange   func([]Limits)
	MonthSpend func(ctx context.Context) map[string]float64
	Log        *slog.Logger
}

type LimitsService struct {
	LimitsDeps
	TTL     time.Duration
	Timeout time.Duration
	now     func() time.Time

	mu       sync.Mutex
	cache    map[string]cached
	inflight map[string]chan struct{}
	last     []Limits
}

type cached struct {
	at  time.Time
	val Limits
}

func NewLimits(d LimitsDeps) *LimitsService {
	deps.Check("usage limits", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &LimitsService{LimitsDeps: d, TTL: 3 * time.Minute, Timeout: 12 * time.Second,
		now: func() time.Time { return time.Now().UTC() }, cache: map[string]cached{}, inflight: map[string]chan struct{}{}}
}

func (s *LimitsService) All(ctx context.Context, force bool) []Limits {
	srcs := s.Sources(ctx)
	out := make([]Limits, len(srcs))
	var wg sync.WaitGroup
	for i, src := range srcs {
		wg.Add(1)
		go func(i int, src Source) {
			defer wg.Done()
			out[i] = s.one(ctx, src, force)
		}(i, src)
	}
	wg.Wait()
	spend := s.MonthSpend(ctx)
	for i := range out {
		if out[i].Kind == runtime.BrainAPI {
			v := spend[out[i].ID]
			out[i].MonthSpendUSD = &v
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == runtime.BrainACP
		}
		return rank(out[i].Status) < rank(out[j].Status)
	})
	s.mu.Lock()
	changed := s.last != nil && !sameLimits(s.last, out)
	s.last = out
	s.mu.Unlock()
	if changed {
		s.OnChange(out)
	}
	return out
}

func rank(status string) int {
	switch status {
	case "ok":
		return 0
	case "error":
		return 1
	}
	return 2
}

func sameLimits(a, b []Limits) bool {
	strip := func(l []Limits) []Limits {
		c := make([]Limits, len(l))
		copy(c, l)
		for i := range c {
			c[i].CheckedAt = nil
		}
		return c
	}
	return reflect.DeepEqual(strip(a), strip(b))
}

func (s *LimitsService) Refresh(id string) {
	s.mu.Lock()
	c, ok := s.cache[id]
	seen := s.last != nil
	s.mu.Unlock()
	if !seen || (ok && s.now().Sub(c.at) < time.Minute) {
		return
	}
	go func() {
		ctx := context.Background()
		for _, src := range s.Sources(ctx) {
			if src.ID == id {
				s.one(ctx, src, true)
				s.All(ctx, false)
				return
			}
		}
	}()
}

func (s *LimitsService) one(ctx context.Context, src Source, force bool) Limits {
	base := Limits{ID: src.ID, Name: src.Name, Kind: src.Kind, Windows: []Window{}, Balances: []Balance{}}
	if src.Read == nil {
		base.Status = "not_reported"
		if src.NotReported != "" {
			base.Hint = &src.NotReported
		}
		return base
	}
	for {
		s.mu.Lock()
		if c, ok := s.cache[src.ID]; ok && !force && s.now().Sub(c.at) < s.TTL {
			s.mu.Unlock()
			return c.val
		}
		if ch, ok := s.inflight[src.ID]; ok {
			s.mu.Unlock()
			select {
			case <-ch:
				force = false
				continue
			case <-ctx.Done():
				return withError(base, "The check was stopped.", "")
			}
		}
		ch := make(chan struct{})
		s.inflight[src.ID] = ch
		s.mu.Unlock()

		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.Timeout)
		v, err := src.Read(rctx)
		cancel()
		now := s.now()
		if err != nil {
			v = withError(base, userText(err), userHint(err))
			s.Log.Info("usage: limits not readable", "source", src.ID, "err", errText(err))
		} else {
			v.ID, v.Name, v.Kind = src.ID, src.Name, src.Kind
			if v.Status == "" {
				v.Status = "ok"
			}
			if v.Windows == nil {
				v.Windows = []Window{}
			}
			if v.Balances == nil {
				v.Balances = []Balance{}
			}
		}
		v.CheckedAt = &now
		s.mu.Lock()
		s.cache[src.ID] = cached{at: now, val: v}
		delete(s.inflight, src.ID)
		s.mu.Unlock()
		close(ch)
		return v
	}
}

func withError(l Limits, msg, hint string) Limits {
	l.Status = "error"
	l.Error = &msg
	if hint != "" {
		l.Hint = &hint
	}
	return l
}

type ReadError struct {
	Msg, HintText string
	Cause         error
}

func (e *ReadError) Error() string {
	if e.Cause != nil {
		return e.Msg + ": " + e.Cause.Error()
	}
	return e.Msg
}

func userText(err error) string {
	if e, ok := err.(*ReadError); ok {
		return e.Msg
	}
	return "Could not read the limits right now."
}

func userHint(err error) string {
	if e, ok := err.(*ReadError); ok {
		return e.HintText
	}
	return "Try again in a few minutes."
}

func errText(err error) string {
	b, _ := json.Marshal(err.Error())
	return string(b)
}
