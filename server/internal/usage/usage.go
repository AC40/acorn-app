// Package usage records the token use of every model call Acorn makes,
// estimates what API calls cost, sums usage up for the Usage page and the
// read_usage tool, and reads how much of each subscription plan is left
// (limits.go).
package usage

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

// Event is the usage of one turn (or of a handoff summary) as the engine
// reports it.
type Event struct {
	At          time.Time
	BotID       string
	BotName     string
	TurnID      string
	RoutineID   string
	RoutineName string
	Brain       runtime.Brain
	Usage       runtime.Usage
}

// Service records and reports usage.
type Service struct {
	st  *store.Store
	log *slog.Logger
	now func() time.Time
	// tz is the user's time zone (days and "today" are local days).
	tz func(ctx context.Context) *time.Location
	// OnRecorded is called after a record is stored (limits refresh).
	OnRecorded func(r store.UsageRecord)
	// Name returns the display name of an agent (kind "acp") or API
	// provider ("api"), "" when unknown. Optional.
	Name func(ctx context.Context, kind, id string) string
}

// New makes the service. tz may be nil (UTC).
func New(st *store.Store, tz func(context.Context) *time.Location, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if tz == nil {
		tz = func(context.Context) *time.Location { return time.UTC }
	}
	return &Service{st: st, log: log, tz: tz, now: func() time.Time { return time.Now().UTC() }}
}

// SetNow replaces the clock (tests).
func (s *Service) SetNow(f func() time.Time) { s.now = f }

// Record stores the usage of a turn. It never fails the caller: errors are
// logged. Turns without any tokens or cost are not stored.
func (s *Service) Record(ctx context.Context, ev Event) {
	r := s.toRecord(ev)
	if r.InputTokens+r.OutputTokens+r.CacheReadTokens+r.CacheWriteTokens == 0 && r.CostUSD == nil {
		return
	}
	if err := s.st.InsertUsage(context.WithoutCancel(ctx), r); err != nil {
		s.log.Warn("usage: cannot record", "bot", ev.BotID, "err", err)
		return
	}
	if s.OnRecorded != nil {
		s.OnRecorded(r)
	}
}

func (s *Service) toRecord(ev Event) store.UsageRecord {
	u := ev.Usage
	at := ev.At
	if at.IsZero() {
		at = s.now()
	}
	source := "turn"
	if u.Source != "" {
		source = u.Source
	}
	model := ev.Brain.Model
	if u.Model != "" {
		model = u.Model
	}
	input := int64(u.InputTokens - u.CacheReadTokens - u.CacheWriteTokens)
	if input < 0 {
		input = 0
	}
	r := store.UsageRecord{
		ID: domain.NewID(), At: at.UTC(), BotID: ev.BotID, BotName: ev.BotName, TurnID: ev.TurnID,
		RoutineID: ev.RoutineID, RoutineName: ev.RoutineName, Source: source,
		BrainKind: ev.Brain.Kind, AgentID: ev.Brain.AgentID, Provider: ev.Brain.Provider, Model: model,
		InputTokens: input, OutputTokens: int64(u.OutputTokens),
		CacheReadTokens: int64(u.CacheReadTokens), CacheWriteTokens: int64(u.CacheWriteTokens),
	}
	switch {
	case u.CostKnown:
		c := u.CostUSD
		r.CostUSD, r.CostSource = &c, u.CostSource
		if r.CostSource == "" {
			r.CostSource = "provider"
		}
	case ev.Brain.Kind == "api":
		if c, ok := Estimate(model, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens); ok {
			r.CostUSD, r.CostSource = &c, "estimate"
		}
	}
	return r
}

// Ranges the report knows.
const (
	RangeToday = "today"
	Range7d    = "7d"
	Range30d   = "30d"
	RangeMonth = "month"
)

// ErrBadRange is returned for an unknown range.
var ErrBadRange = errors.New("usage: unknown range")

// Totals sums up usage. CostUSD is money spent on API keys (real where the
// provider reported it, else estimated at list prices); AgentCostUSD is
// what agents on a subscription reported their use to be worth at API
// prices (not billed).
type Totals struct {
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	TotalTokens      int64   `json:"totalTokens"`
	Turns            int     `json:"turns"`
	CostUSD          float64 `json:"costUsd"`
	CostEstimated    bool    `json:"costEstimated"`
	UnpricedTurns    int     `json:"unpricedTurns"`
	AgentCostUSD     float64 `json:"agentCostUsd"`
}

func (t *Totals) add(r store.UsageRecord) {
	t.InputTokens += r.InputTokens
	t.OutputTokens += r.OutputTokens
	t.CacheReadTokens += r.CacheReadTokens
	t.CacheWriteTokens += r.CacheWriteTokens
	t.TotalTokens += r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheWriteTokens
	t.Turns++
	switch {
	case r.CostUSD != nil && r.CostSource == "agent":
		t.AgentCostUSD += *r.CostUSD
	case r.CostUSD != nil:
		t.CostUSD += *r.CostUSD
		if r.CostSource == "estimate" {
			t.CostEstimated = true
		}
	case r.BrainKind == "api":
		t.UnpricedTurns++
	}
}

// Day is the usage of one local day.
type Day struct {
	Date string `json:"date"` // YYYY-MM-DD in the user's time zone
	Totals
}

// Group is the usage of one bot, model or provider.
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is "acp" (subscription agent) or "api" (API key); for bots and
	// routines it is "".
	Kind string `json:"kind,omitempty"`
	// Provider is the agent or provider id a model belongs to.
	Provider string `json:"provider,omitempty"`
	Totals
}

// Report is the answer of GET /api/usage.
type Report struct {
	Range      string    `json:"range"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	TimeZone   string    `json:"timeZone"`
	Totals     Totals    `json:"totals"`
	Days       []Day     `json:"days"`
	ByBot      []Group   `json:"byBot"`
	ByModel    []Group   `json:"byModel"`
	ByProvider []Group   `json:"byProvider"`
	ByRoutine  []Group   `json:"byRoutine"`
	PricesAsOf string    `json:"pricesAsOf"`
}

// Query selects a report.
type Query struct {
	Range string // today | 7d | 30d | month ("" = 7d)
	BotID string // "" = all bots
	// GroupBy limits the breakdowns to these ("bot", "model", "provider",
	// "routine", "day"); empty = all.
	GroupBy []string
}

// Bounds returns the start and end of a range in loc: today and month start
// at local midnight; 7d and 30d are the last 7 or 30 local days, today
// included.
func Bounds(rng string, now time.Time, loc *time.Location) (from, to time.Time, err error) {
	n := now.In(loc)
	midnight := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	to = midnight.AddDate(0, 0, 1)
	switch rng {
	case RangeToday:
		from = midnight
	case Range7d, "":
		from = midnight.AddDate(0, 0, -6)
	case Range30d:
		from = midnight.AddDate(0, 0, -29)
	case RangeMonth:
		from = time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, loc)
	default:
		return time.Time{}, time.Time{}, ErrBadRange
	}
	return from, to, nil
}

// Report sums up the usage of a range.
func (s *Service) Report(ctx context.Context, q Query) (Report, error) {
	loc := s.tz(ctx)
	if q.Range == "" {
		q.Range = Range7d
	}
	from, to, err := Bounds(q.Range, s.now(), loc)
	if err != nil {
		return Report{}, err
	}
	recs, err := s.st.UsageRecords(ctx, store.UsageFilter{From: from, To: to, BotID: q.BotID})
	if err != nil {
		return Report{}, err
	}
	rep := Summarize(recs, q, from, to, loc)
	if s.Name != nil {
		for i, g := range rep.ByProvider {
			if n := s.Name(ctx, g.Kind, g.ID); n != "" && g.ID != "" {
				rep.ByProvider[i].Name = n
			}
		}
	}
	return rep, nil
}

// Summarize builds a report from records (exported for tests and tools).
func Summarize(recs []store.UsageRecord, q Query, from, to time.Time, loc *time.Location) Report {
	want := func(g string) bool {
		if len(q.GroupBy) == 0 {
			return true
		}
		for _, x := range q.GroupBy {
			if x == g {
				return true
			}
		}
		return false
	}
	rep := Report{Range: q.Range, From: from.UTC(), To: to.UTC(), TimeZone: loc.String(), PricesAsOf: PricesAsOf,
		Days: []Day{}, ByBot: []Group{}, ByModel: []Group{}, ByProvider: []Group{}, ByRoutine: []Group{}}
	days := map[string]*Day{}
	if want("day") {
		for d := from.In(loc); d.Before(to); d = d.AddDate(0, 0, 1) {
			key := d.Format("2006-01-02")
			rep.Days = append(rep.Days, Day{Date: key})
		}
		for i := range rep.Days {
			days[rep.Days[i].Date] = &rep.Days[i]
		}
	}
	bots, models, provs, routs := groups{}, groups{}, groups{}, groups{}
	for _, r := range recs {
		rep.Totals.add(r)
		if d := days[r.At.In(loc).Format("2006-01-02")]; d != nil {
			d.add(r)
		}
		pid, pname, kind := providerOf(r)
		if want("bot") {
			name := r.BotName
			if name == "" {
				name = "Deleted bot"
			}
			bots.get(r.BotID, name, "", "").add(r)
		}
		if want("model") {
			m := r.Model
			name := m
			if m == "" {
				name = "Default model"
			}
			models.get(pid+"|"+m, name, kind, pid).add(r)
		}
		if want("provider") {
			provs.get(pid, pname, kind, "").add(r)
		}
		if want("routine") && r.RoutineID != "" {
			name := r.RoutineName
			if name == "" {
				name = "Deleted routine"
			}
			routs.get(r.RoutineID, name, "", "").add(r)
		}
	}
	rep.ByBot, rep.ByModel, rep.ByProvider, rep.ByRoutine = bots.sorted(), models.sorted(), provs.sorted(), routs.sorted()
	for i := range rep.ByModel {
		_, m, _ := strings.Cut(rep.ByModel[i].ID, "|")
		rep.ByModel[i].ID = m
	}
	return rep
}

// providerOf returns the id, display name and kind of what ran a record.
func providerOf(r store.UsageRecord) (id, name, kind string) {
	if r.BrainKind == "api" {
		return r.Provider, ProviderName(r.Provider), "api"
	}
	return r.AgentID, AgentName(r.AgentID), "acp"
}

// AgentName is a short display name for well-known agent ids.
func AgentName(id string) string {
	switch id {
	case "claude-acp":
		return "Claude"
	case "codex-acp":
		return "Codex"
	case "gemini":
		return "Gemini CLI"
	case "github-copilot-cli":
		return "GitHub Copilot"
	case "opencode":
		return "OpenCode"
	case "antigravity-acp":
		return "Antigravity"
	case "cursor":
		return "Cursor"
	case "":
		return "Unknown agent"
	}
	return id
}

// ProviderName is a display name for an API provider id.
func ProviderName(id string) string {
	switch id {
	case "anthropic":
		return "Anthropic API"
	case "openai":
		return "OpenAI API"
	case "openrouter":
		return "OpenRouter"
	case "google":
		return "Google Gemini API"
	case "":
		return "Unknown provider"
	}
	return id
}

type groups map[string]*Group

func (g groups) get(id, name, kind, provider string) *Group {
	if x := g[id]; x != nil {
		return x
	}
	x := &Group{ID: id, Name: name, Kind: kind, Provider: provider}
	g[id] = x
	return x
}

// sorted orders groups by cost, then by tokens.
func (g groups) sorted() []Group {
	out := make([]Group, 0, len(g))
	for _, x := range g {
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.CostUSD != b.CostUSD {
			return a.CostUSD > b.CostUSD
		}
		if a.TotalTokens != b.TotalTokens {
			return a.TotalTokens > b.TotalTokens
		}
		return a.Name < b.Name
	})
	return out
}
