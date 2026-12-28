package store

import (
	"context"
	"testing"

	"acorn/internal/domain"
)

func TestDeleteTaskLeavesNothingOfItsThread(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := domain.Now()
	b := newBot(t, s, "ada")
	var tasks []domain.Task
	for _, id := range []string{"gone", "kept"} {
		task := domain.Task{ID: id, OwnerID: b.ID, WorkerID: b.ID, ThreadID: "thread-" + id, CreatedAt: now, UpdatedAt: now}
		tasks = append(tasks, task)
		if err := s.CreateTasks(ctx, []domain.Task{task}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateItem(ctx, &domain.Item{ThreadID: task.ThreadID, Kind: domain.KindUserMessage, Status: domain.ItemDone}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateTurn(ctx, domain.Turn{ID: "turn-" + id, ThreadID: task.ThreadID, BotID: b.ID, StartedAt: now}); err != nil {
			t.Fatal(err)
		}
		r := domain.ApprovalRequest{ID: "ask-" + id, BotID: b.ID, ThreadID: task.ThreadID, State: domain.ApprovalAllowed, CreatedAt: now}
		if err := s.CreateApprovalRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
		if err := s.AddAutoDecision(ctx, domain.AutoDecision{ID: "auto-" + id, BotID: b.ID, ThreadID: task.ThreadID, At: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutRuntimeSession(ctx, domain.RuntimeSession{BotID: b.ID, Harness: "acp#" + id, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	kept := len(textsWith(t, s, "kept"))
	if gone := len(textsWith(t, s, "gone")); gone != kept || gone < 10 {
		t.Fatalf("%d and %d columns", gone, kept)
	}
	if err := s.DeleteTask(ctx, tasks[0]); err != nil {
		t.Fatal(err)
	}
	if left := textsWith(t, s, "gone"); len(left) != 0 {
		t.Fatalf("something is left in %v", left)
	}
	if n := len(textsWith(t, s, "kept")); n != kept {
		t.Fatalf("the other task lost something: %d of %d", n, kept)
	}
}

func TestTaskAndItsRulesEndTogether(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := domain.Now()
	b := newBot(t, s, "ada")
	task := domain.Task{ID: "t", OwnerID: b.ID, WorkerID: b.ID, ThreadID: "tt", State: domain.TaskRunning, CreatedAt: now, UpdatedAt: now}
	if err := s.CreateTasks(ctx, []domain.Task{task}); err != nil {
		t.Fatal(err)
	}
	rule := domain.ApprovalRule{ID: "r", BotID: &b.ID, Action: domain.ActionAllow, CreatedAt: now, Ends: &domain.RuleEnds{From: now, TaskID: task.ID}}
	if err := s.CreateRule(ctx, rule); err != nil {
		t.Fatal(err)
	}
	ended := func() bool {
		t.Helper()
		r, err := s.Rule(ctx, rule.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r.EndedAt != nil
	}
	task.State = domain.TaskDone
	if _, err := s.db.Exec(`CREATE TRIGGER full BEFORE UPDATE ON tasks BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTask(ctx, task); err == nil || ended() {
		t.Fatalf("the rule ended without its task (%v)", err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER full`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTask(ctx, task); err != nil || !ended() {
		t.Fatalf("the rule goes on without its task (%v)", err)
	}
}

func TestWaitingTasksAreNeverStored(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := domain.Now()
	b := newBot(t, s, "ada")
	task := domain.Task{ID: "t", OwnerID: b.ID, WorkerID: b.ID, ThreadID: "tt", State: domain.TaskRunning, CreatedAt: now, UpdatedAt: now}
	if err := s.CreateTasks(ctx, []domain.Task{task}); err != nil {
		t.Fatal(err)
	}
	task.State = domain.TaskWaiting
	if s.UpdateTask(ctx, task) == nil {
		t.Error("a running task was stored as waiting")
	}
	if got, err := s.Task(ctx, "t"); err != nil || got.State != domain.TaskRunning {
		t.Errorf("%q %v", got.State, err)
	}
	task.ID, task.ThreadID = "new", "new"
	if s.CreateTasks(ctx, []domain.Task{task}) == nil {
		t.Error("a new task was stored as waiting")
	}
}
