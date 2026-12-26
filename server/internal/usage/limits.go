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

// Window is one allowance of a plan: how much of it is used and when it
// starts again.
type Window struct {
	ID string `json:"id"` // five_hour, seven_day, seven_day_opus, primary, secondary, …
	// Label is short text for people: "Session", "Week", "Opus week".
	Label string `json:"label"`
	// Kind is session | weekly | monthly | other.
	Kind          string     `json:"kind"`
	UsedPercent   float64    `json:"usedPercent"`
	ResetsAt      *time.Time `json:"resetsAt"`
	WindowMinutes int        `json:"windowMinutes,omitempty"`
}

// Balance is money left on an API key or account.
type Balance struct {
	Currency string `json:"currency"` // "USD"
	// Remaining is money left; nil when unknown (e.g. no limit set).
	Remaining *float64 `json:"remaining"`
	// Limit is the key's spending limit; nil = none.
	Limit *float64 `json:"limit"`
	// Used is what the key or account spent so far.
	Used *float64 `json:"used"`
	// Label says what the numbers are about: "Key limit", "Account credits".
	Label string `json:"label"`
}

// Limits is what one signed-in agent or configured API provider reports
// about its plan or balance.
type Limits struct {
	ID   string `json:"id"`   // agent id or provider id
	Name string `json:"name"` // "Claude", "Codex", "OpenRouter"
	// Kind is "acp" (agent on a subscription) or "api" (API key).
	Kind runtime.BrainKind `json:"kind"`
	// Status: ok | not_reported (the agent or provider offers no such data)
	// | error (it could not be read now; see Error and Hint).
	Status    string     `json:"status"`
	Plan      *string    `json:"plan"` // "Max", "Pro", "Plus" when known
	Windows   []Window   `json:"windows"`
	Balances  []Balance  `json:"balances"`
	Error     *string    `json:"error"`
	Hint      *string    `json:"hint"`
	CheckedAt *time.Time `json:"checkedAt"`
	// MonthSpendUSD is what Acorn recorded for this API provider since the
	// start of the month (real or estimated); nil for agents.
	MonthSpendUSD *float64 `json:"monthSpendUsd"`
}

// Source is something that may report limits.
type Source struct {
	ID, Name string
	Kind     runtime.BrainKind
	// Read fetches the current limits. Nil means the source does not
	// report any (status not_reported).
	Read func(ctx context.Context) (Limits, error)
	// NotReported is the text shown when Read is nil.
	NotReported string
}

// LimitsDeps are what the service works with. Log has a default.
type LimitsDeps struct {
	// Sources lists the agents and providers the user has, now.
	Sources func(ctx context.Context) []Source
	// OnChange is called with the full list when a refresh changed it.
	OnChange func([]Limits)
	// MonthSpend returns the month's spend per API provider id.
	MonthSpend func(ctx context.Context) map[string]float64
	Log        *slog.Logger
}

// LimitsService reads limits from sources, caches them and says when they
// change. Reads run in the background of requests, never in a turn.
type LimitsService struct {
	LimitsDeps
	// TTL is how long a reading is kept (default 3 minutes).
	TTL time.Duration
	// Timeout bounds one read (default 12 s).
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

// NewLimits makes the service.
func NewLimits(d LimitsDeps) *LimitsService {
	deps.Check("usage limits", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &LimitsService{LimitsDeps: d, TTL: 3 * time.Minute, Timeout: 12 * time.Second,
		now: func() time.Time { return time.Now().UTC() }, cache: map[string]cached{}, inflight: map[string]chan struct{}{}}
}

// All returns the limits of every source, in parallel. Fresh cached values
// are used unless force is set.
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

// sameLimits compares two readings without their check times.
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

// Refresh re-reads one source in the background (after a turn on it), if
// its reading is older than a minute. Changes are announced with OnChange.
func (s *LimitsService) Refresh(id string) {
	s.mu.Lock()
	c, ok := s.cache[id]
	seen := s.last != nil
	s.mu.Unlock()
	if !seen || (ok && s.now().Sub(c.at) < time.Minute) {
		return // nobody looked yet, or it is fresh enough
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
				force = false // use what the other read found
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

// ReadError is an error with texts for people.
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

// errText is an error for the log. Readers never put tokens into errors.
func errText(err error) string {
	b, _ := json.Marshal(err.Error())
	return string(b)
}
