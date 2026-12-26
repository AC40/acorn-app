package usage

import (
	"context"
	"math"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestPriceOf(t *testing.T) {
	cases := []struct {
		model string
		want  float64 // input price
		ok    bool
	}{
		{"claude-opus-5-5", 4, true},
		{"claude-opus-5", 5, true},
		{"claude-opus-4-5-20251101", 5, true},
		{"claude-opus-4", 15, true},
		{"anthropic/claude-sonnet-5-5", 2, true},
		{"gpt-5-mini", 0.25, true},
		{"gpt-5", 1.25, true},
		{"gpt-5-2025-08-07", 1.25, true},
		{"claude-opus-5@20260915", 5, true},
		{"claude-sonnet-4-5-20250929", 3, true},
		{"claude-opus-4-0", 15, true}, // the other name of claude-opus-4
		{"claude-sonnet-4-0", 3, true},
		{"claude-3-5-haiku-latest", 0.80, true},
		{"claude-opus-5.5", 4, true},
		{"gemini-2.0-flash-001", 0.10, true},
		// A relative with another name can cost ten times as much.
		{"gpt-5-pro", 0, false},
		{"gpt-5-pro-2025-10-06", 0, false},
		{"o3-pro", 0, false},
		{"gpt-5.1", 0, false},
		{"claude-opus-5-9", 0, false},
		{"gpt-50", 0, false},
		{"models/gemini-2.5-flash", 0.30, true},
		{"gemini-2.5-flash-lite", 0.10, true},
		{"llama-4", 0, false},
		{"", 0, false},
	}
	l := builtIn(t)
	for _, c := range cases {
		p, ok := l.of(c.model)
		if ok != c.ok || !near(p.Input, c.want) {
			t.Errorf("of(%q) = %v, %v; want input %v, %v", c.model, p.Input, ok, c.want, c.ok)
		}
	}
}

func TestEstimate(t *testing.T) {
	l := builtIn(t)
	// Opus 5.5: $4 in, $20 out, $0.20 cache read, $5 cache write per 1M.
	c, ok := l.estimate("claude-opus-5-5", 1_000_000, 100_000, 2_000_000, 10_000)
	want := 4.0 + 2.0 + 0.4 + 0.05
	if !ok || !near(c, want) {
		t.Fatalf("Estimate = %v, %v; want %v", c, ok, want)
	}
	// No cache price: cache tokens cost input price.
	c, _ = l.estimate("gpt-5", 0, 0, 0, 1_000_000)
	if !near(c, 1.25) {
		t.Fatalf("cache write without a price = %v", c)
	}
	if _, ok := l.estimate("unknown-model", 1, 1, 0, 0); ok {
		t.Fatal("unknown model has a price")
	}
}

// builtIn is the table of this version, without a list from the internet.
func builtIn(t *testing.T) *Prices {
	t.Helper()
	return NewPrices(PriceDeps{File: filepath.Join(t.TempDir(), "prices.json"), Client: http.DefaultClient, On: func(context.Context) bool { return false }})
}

func noNote(context.Context, string, string, string) error { return nil }

func utc(context.Context) *time.Location { return time.UTC }

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), storetest.File(t, filepath.Join(t.TempDir(), "a.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestRecordCosts(t *testing.T) {
	st := openStore(t)
	s := New(Deps{Store: st, Zone: utc, Notify: noNote, Prices: builtIn(t)})
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ctx := context.Background()
	var got []store.UsageRecord
	s.of.Recorded = func(r store.UsageRecord) { got = append(got, r) }

	// API key, priced model: estimate from the table; input without cache.
	s.Record(ctx, Event{BotID: "b1", BotName: "Ada", Brain: runtime.Brain{Kind: "api", Provider: "anthropic", Model: "claude-opus-5-5"},
		Usage: runtime.Usage{InputTokens: 1_500_000, CacheReadTokens: 400_000, CacheWriteTokens: 100_000, OutputTokens: 100_000}})
	// OpenRouter: the reported cost wins.
	s.Record(ctx, Event{BotID: "b1", BotName: "Ada", Brain: runtime.Brain{Kind: "api", Provider: "openrouter", Model: "openai/gpt-5"},
		Usage: runtime.Usage{InputTokens: 10, OutputTokens: 10, CostUSD: 0.0123, CostKnown: true, CostSource: "provider"}})
	// Subscription agent: tokens and the agent's own value, not spend.
	s.Record(ctx, Event{BotID: "b2", BotName: "Bo", RoutineID: "r1", RoutineName: "Morning", Brain: runtime.Brain{Kind: "acp", AgentID: "claude-acp"},
		Usage: runtime.Usage{InputTokens: 300, OutputTokens: 20, Model: "claude-sonnet-5-5", CostUSD: 0.5, CostKnown: true, CostSource: "agent"}})
	// Unpriced API model.
	s.Record(ctx, Event{BotID: "b2", BotName: "Bo", Brain: runtime.Brain{Kind: "api", Provider: "local", Model: "llama-4"},
		Usage: runtime.Usage{InputTokens: 5, OutputTokens: 5}})
	// Nothing used: not stored.
	s.Record(ctx, Event{BotID: "b2", Brain: runtime.Brain{Kind: "acp", AgentID: "claude-acp"}})

	if len(got) != 4 {
		t.Fatalf("recorded %d, want 4", len(got))
	}
	r := got[0]
	if r.InputTokens != 1_000_000 || r.CacheReadTokens != 400_000 || r.CacheWriteTokens != 100_000 || r.CostSource != "estimate" {
		t.Fatalf("api record = %+v", r)
	}
	if want := 4.0 + 2.0 + 0.08 + 0.5; r.CostUSD == nil || !near(*r.CostUSD, want) {
		t.Fatalf("api cost = %v, want %v", r.CostUSD, want)
	}
	if got[1].CostSource != "provider" || !near(*got[1].CostUSD, 0.0123) {
		t.Fatalf("openrouter record = %+v", got[1])
	}
	if got[2].Model != "claude-sonnet-5-5" || got[2].CostSource != "agent" || got[2].Source != "turn" {
		t.Fatalf("agent record = %+v", got[2])
	}
	if got[3].CostUSD != nil {
		t.Fatal("unpriced model got a cost")
	}

	rep, err := s.Report(ctx, Query{Range: RangeToday})
	if err != nil {
		t.Fatal(err)
	}
	tot := rep.Totals
	if tot.Turns != 4 || !near(tot.CostUSD, 6.58+0.0123) || !tot.CostEstimated || !near(tot.AgentCostUSD, 0.5) || tot.UnpricedTurns != 1 {
		t.Fatalf("totals = %+v", tot)
	}
	if len(rep.ByBot) != 2 || rep.ByBot[0].Name != "Ada" {
		t.Fatalf("byBot = %+v", rep.ByBot)
	}
	if len(rep.ByRoutine) != 1 || rep.ByRoutine[0].Name != "Morning" {
		t.Fatalf("byRoutine = %+v", rep.ByRoutine)
	}
	if len(rep.ByProvider) != 4 || rep.ByProvider[0].ID != "anthropic" || rep.ByProvider[0].Kind != "api" {
		t.Fatalf("byProvider = %+v", rep.ByProvider)
	}
	var claude *Group
	for i := range rep.ByProvider {
		if rep.ByProvider[i].ID == "claude-acp" {
			claude = &rep.ByProvider[i]
		}
	}
	if claude == nil || claude.Name != "Claude" || claude.Kind != "acp" || claude.CostUSD != 0 {
		t.Fatalf("claude group = %+v", claude)
	}
	foundModel := false
	for _, m := range rep.ByModel {
		if m.ID == "claude-sonnet-5-5" && m.Provider == "claude-acp" {
			foundModel = true
		}
	}
	if !foundModel {
		t.Fatalf("byModel = %+v", rep.ByModel)
	}

	// One bot only.
	rep, _ = s.Report(ctx, Query{Range: RangeToday, BotID: "b2"})
	if rep.Totals.Turns != 2 || len(rep.ByBot) != 1 || rep.ByBot[0].ID != "b2" {
		t.Fatalf("filtered report = %+v", rep)
	}
}

func TestBoundsAndDays(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	// 23:30 UTC on Dec 18 is 00:30 on Dec 19 in Berlin.
	now := time.Date(2026, 12, 18, 23, 30, 0, 0, time.UTC)
	from, to, err := bounds(RangeToday, now, berlin)
	if err != nil || from.In(berlin).Day() != 19 || to.Sub(from) != 24*time.Hour {
		t.Fatalf("today = %v..%v %v", from, to, err)
	}
	from, _, _ = bounds(Range7d, now, berlin)
	if from.In(berlin).Day() != 13 {
		t.Fatalf("7d from = %v", from.In(berlin))
	}
	from, _, _ = bounds(Range30d, now, berlin)
	if got := from.In(berlin); got.Month() != 11 || got.Day() != 20 {
		t.Fatalf("30d from = %v", got)
	}
	from, _, _ = bounds(RangeMonth, now, berlin)
	if got := from.In(berlin); got.Month() != 12 || got.Day() != 1 || got.Hour() != 0 {
		t.Fatalf("month from = %v", got)
	}
	if _, _, err := bounds("year", now, berlin); err == nil {
		t.Fatalf("bad range err = %v", err)
	}

	// Records fall into local days; empty days are listed.
	from, to, _ = bounds(Range7d, now, berlin)
	cost := 1.0
	recs := []store.UsageRecord{
		{At: time.Date(2026, 12, 18, 23, 10, 0, 0, time.UTC), BotID: "b", InputTokens: 10, BrainKind: "api", CostUSD: &cost, CostSource: "estimate"},
		{At: time.Date(2026, 12, 18, 22, 50, 0, 0, time.UTC), BotID: "b", InputTokens: 5, BrainKind: "acp"},
	}
	rep := summarize(recs, Query{Range: Range7d}, from, to, berlin)
	if len(rep.Days) != 7 || rep.Days[0].Date != "2026-12-13" || rep.Days[6].Date != "2026-12-19" {
		t.Fatalf("days = %+v", rep.Days)
	}
	if rep.Days[6].InputTokens != 10 || rep.Days[5].InputTokens != 5 || rep.Days[0].Turns != 0 {
		t.Fatalf("day sums = %+v", rep.Days)
	}
	if rep.TimeZone != "Europe/Berlin" {
		t.Fatalf("tz = %q", rep.TimeZone)
	}
}

func TestRecordSummarySource(t *testing.T) {
	st := openStore(t)
	s := New(Deps{Store: st, Zone: utc, Notify: noNote, Prices: builtIn(t)})
	ctx := context.Background()
	s.Record(ctx, Event{BotID: "b", Brain: runtime.Brain{Kind: "api", Provider: "openai", Model: "gpt-5"},
		Usage: runtime.Usage{InputTokens: 100, OutputTokens: 10, Source: "summary"}})
	recs, err := st.UsageRecords(ctx, store.UsageFilter{From: time.Unix(0, 0), To: time.Now().Add(time.Hour)})
	if err != nil || len(recs) != 1 || recs[0].Source != "summary" || recs[0].CostSource != "estimate" {
		t.Fatalf("recs = %+v %v", recs, err)
	}
}
