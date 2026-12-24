package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
)

// Migration 3 turns each routine's schedule into a schedule trigger and
// keeps its next run, so existing routines go on working.
func TestMigrationMakesScheduleTriggers(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "acorn.db")
	all := migrations
	migrations = all[:2]
	s, err := Open(ctx, path, NewDevSealer())
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	next := time.Date(2026, 12, 19, 7, 0, 0, 0, time.UTC)
	last := next.Add(-24 * time.Hour)
	sched := domain.Schedule{Type: domain.ScheduleCron, Cron: "0 8 * * *", Timezone: "Europe/Berlin"}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO routines (id, bot_id, name, prompt, schedule, enabled, notify, created_by,
		last_run_at, next_run_at, last_status, created_at, updated_at) VALUES ('r1', 'b1', 'Daily', 'Say hi', ?, 1, 'always', 'user', ?, ?, 'ok', 1, 1)`,
		toJSON(sched), ms(last), ms(next)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO routine_runs (id, routine_id, started_at, status, scheduled_for) VALUES ('x1', 'r1', 5, 'ok', 5)`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts, err := s.RoutineTriggers(ctx, "r1")
	if err != nil || len(ts) != 1 {
		t.Fatalf("triggers %+v %v", ts, err)
	}
	tr := ts[0]
	if tr.ID != "r1s" || tr.Type != domain.TriggerSchedule || tr.Schedule == nil || *tr.Schedule != sched {
		t.Fatalf("trigger %+v", tr)
	}
	if tr.State.NextRunAt == nil || !tr.State.NextRunAt.Equal(next) || tr.State.LastFiredAt == nil || !tr.State.LastFiredAt.Equal(last) {
		t.Fatalf("state %+v", tr.State)
	}
	runs, err := s.RoutineRuns(ctx, "r1", 10)
	if err != nil || len(runs) != 1 || runs[0].Trigger != domain.TriggerSchedule || runs[0].Reason != nil {
		t.Fatalf("runs %+v %v", runs, err)
	}
}

func TestTriggerSecretsAreSealed(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Now()
	if err := s.SaveRoutineTriggers(ctx, "r", []domain.Trigger{{ID: "t1", Type: domain.TriggerWebhook}}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTriggerKey(ctx, "t1", "acw_secretvalue", "••••alue"); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	_ = s.db.QueryRowContext(ctx, `SELECT key_sealed FROM routine_triggers WHERE id = 't1'`).Scan(&raw)
	if len(raw) == 0 || string(raw) == "acw_secretvalue" {
		t.Fatal("key stored in plain text")
	}
	key, signing, err := s.TriggerSecrets(ctx, "t1")
	if err != nil || key != "acw_secretvalue" || signing != "" {
		t.Fatalf("%q %q %v", key, signing, err)
	}
	tr, _ := s.RoutineTrigger(ctx, "t1")
	if tr.Webhook == nil || tr.Webhook.KeyHint != "••••alue" || tr.Webhook.Signed {
		t.Fatalf("%+v", tr.Webhook)
	}
	// Saving the list again keeps the key; dropping the trigger removes it.
	if err := s.SaveRoutineTriggers(ctx, "r", []domain.Trigger{{ID: "t1", Type: domain.TriggerWebhook, Paused: true}}, now); err != nil {
		t.Fatal(err)
	}
	if key, _, _ := s.TriggerSecrets(ctx, "t1"); key != "acw_secretvalue" {
		t.Fatal("key lost on save")
	}
	if err := s.SaveRoutineTriggers(ctx, "r", nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RoutineTrigger(ctx, "t1"); err != ErrNotFound {
		t.Fatalf("not removed: %v", err)
	}
}
