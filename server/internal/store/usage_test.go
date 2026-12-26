package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
)

// The turn summaries of a server that did not count usage become usage
// records with the bot, routine and brain.
func TestUsageBackfill(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "acorn.db")
	s := openAt(t, path, "CREATE TABLE usage")
	now := domain.Now()
	bot := domain.Bot{ID: "b1", ThreadID: "t1"}
	r := domain.Routine{ID: domain.NewID(), BotID: bot.ID, Name: "Morning news", Prompt: "p",
		Schedule: domain.Schedule{Type: "interval", EverySeconds: 3600}, Enabled: true, Notify: domain.NotifyAlways,
		CreatedBy: "user", CreatedAt: now, UpdatedAt: now}
	// Plain SQL: this database is older than what the store writes.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO bots (id, handle, name, avatar, brain, permissions, approval_preset, thread_id, created_at, updated_at, last_activity_at)
		VALUES ('b1', 'ada', 'ada', '{}', '{}', '{}', 'balanced', 't1', 0, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO threads (id, bot_id, created_at) VALUES ('t1', 'b1', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO routines (id, bot_id, name, prompt, schedule, enabled, notify, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?)`, r.ID, r.BotID, r.Name, r.Prompt, toJSON(r.Schedule), r.Notify, r.CreatedBy, ms(now), ms(now)); err != nil {
		t.Fatal(err)
	}
	add := func(kind domain.ItemKind, turn *string, data any) {
		it := domain.Item{ThreadID: bot.ThreadID, TurnID: turn, Kind: kind, Author: domain.Author{Type: "system"},
			Status: domain.ItemDone, Data: domain.MustJSON(data), CreatedAt: now, UpdatedAt: now}
		if err := s.CreateItem(ctx, &it); err != nil {
			t.Fatal(err)
		}
	}
	t1, t2, t3 := "turn-1", "turn-2", "turn-3"
	brain := domain.Brain{Kind: "api", Provider: "anthropic", Model: "claude-opus-5-5"}
	add(domain.KindTurnSummary, &t1, domain.TurnSummaryData{Brain: brain, Usage: &domain.UsageTotal{InputTokens: 100, OutputTokens: 7}})
	add(domain.KindRoutineRun, &t2, domain.RoutineRunData{RoutineID: r.ID, RoutineName: r.Name})
	add(domain.KindTurnSummary, &t2, domain.TurnSummaryData{Brain: domain.Brain{Kind: "acp", AgentID: "claude-acp"}, Usage: &domain.UsageTotal{InputTokens: 50, OutputTokens: 5}})
	add(domain.KindTurnSummary, &t3, domain.TurnSummaryData{Brain: brain}) // no usage: skipped
	s.Close()

	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	recs, err := s.UsageRecords(ctx, UsageFilter{From: now.Add(-time.Hour), To: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("records = %+v", recs)
	}
	a, b := recs[0], recs[1]
	if a.TurnID == t2 {
		a, b = b, a
	}
	if a.BotID != bot.ID || a.BotName != "ada" || a.BrainKind != "api" || a.Provider != "anthropic" || a.Model != "claude-opus-5-5" ||
		a.InputTokens != 100 || a.OutputTokens != 7 || a.RoutineID != "" || a.Source != "turn" || a.CostUSD != nil {
		t.Fatalf("api record = %+v", a)
	}
	if b.AgentID != "claude-acp" || b.RoutineID != r.ID || b.RoutineName != "Morning news" || b.InputTokens != 50 {
		t.Fatalf("routine record = %+v", b)
	}
	// Bot filter.
	recs, _ = s.UsageRecords(ctx, UsageFilter{From: now.Add(-time.Hour), To: now.Add(time.Hour), BotID: "other"})
	if len(recs) != 0 {
		t.Fatalf("filtered = %d", len(recs))
	}
}
