package engine

import (
	"context"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// waitedForUser reports whether a task stood at a request for approval when
// the server stopped: the request is the last thing in its thread.
func (e *Engine) waitedForUser(ctx context.Context, t domain.Task) bool {
	items, err := e.Store.ItemsByKind(ctx, t.ThreadID, []domain.ItemKind{domain.KindApproval, domain.KindToolCall, domain.KindAssistantMessage}, 0, 1)
	return err == nil && len(items) == 1 && items[0].Kind == domain.KindApproval && items[0].Status == domain.ItemCancelled
}

// restoreTasks goes on with the tasks of the last run of the server. A task
// that waited for the user did nothing when the server stopped: the restart
// does not count against it, and a command there never started and asks again.
func (e *Engine) restoreTasks(ctx context.Context) error {
	// Wake-ups that waited are made again from the tasks.
	if old, err := e.Store.ItemsWithStatus(ctx, domain.KindTaskResults, domain.ItemQueued); err == nil {
		for _, it := range old {
			it.Status = domain.ItemCancelled
			_ = e.Writer.Update(ctx, &it)
		}
	}
	running, err := e.Store.Tasks(ctx, store.TaskFilter{States: []domain.TaskState{domain.TaskRunning}, OldestFirst: true})
	if err != nil {
		return err
	}
	e.tasks.mu.Lock()
	for _, t := range running {
		t.UpdatedAt = e.cfg.Now()
		waited := e.waitedForUser(ctx, t)
		if !waited {
			t.Resumes++
		}
		switch {
		case t.Kind == domain.TaskCommand && waited:
			t.State, t.StartedAt = domain.TaskQueued, nil
		case t.Kind == domain.TaskCommand:
			t.State, t.Error = domain.TaskFailed, domain.Ptr("The Acorn server restarted while the command ran, which ended it.")
		case t.Resumes > maxTaskResumes:
			t.State, t.Error = domain.TaskFailed, domain.Ptr("The Acorn server restarted several times while this task ran, so it was given up.")
		default:
			t.State = domain.TaskQueued
		}
		if t.Ended() {
			now := e.cfg.Now()
			t.FinishedAt = &now
		}
		if err := e.Store.UpdateTask(ctx, t); err != nil {
			e.tasks.mu.Unlock()
			return err
		}
	}
	ended, err := e.Store.Tasks(ctx, store.TaskFilter{States: endedTaskStates, Undelivered: true, OldestFirst: true})
	if err == nil {
		seen := map[string]bool{}
		for _, t := range ended {
			if t.Report != domain.ReportUser && !seen[t.BatchID] {
				seen[t.BatchID] = true
				e.wakeLocked(ctx, t)
			}
		}
	}
	e.tasks.mu.Unlock()
	e.dispatchTasks()
	return err
}
