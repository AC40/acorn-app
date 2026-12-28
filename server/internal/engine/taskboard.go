package engine

import (
	"context"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

type taskBoard struct {
	beforeActorMu sync.Mutex

	liveMu sync.Mutex
	live   map[string]*taskLive
}

type taskLive struct {
	activity string
	steps    int
	approval string
	stopBy   string
	retry    bool
	late     *input
	cancel   context.CancelFunc
	lastPub  time.Time
	pubTimer bool
}

func (b *taskBoard) get(id string) *taskLive {
	if b.live == nil {
		b.live = map[string]*taskLive{}
	}
	l := b.live[id]
	if l == nil {
		l = &taskLive{}
		b.live[id] = l
	}
	return l
}

func (b *taskBoard) with(id string, fn func(l *taskLive)) {
	b.liveMu.Lock()
	defer b.liveMu.Unlock()
	fn(b.get(id))
}

func (b *taskBoard) drop(id string) {
	b.liveMu.Lock()
	defer b.liveMu.Unlock()
	delete(b.live, id)
}

func (b *taskBoard) peek(id string) (taskLive, bool) {
	b.liveMu.Lock()
	defer b.liveMu.Unlock()
	if l := b.live[id]; l != nil {
		return *l, true
	}
	return taskLive{}, false
}

func (e *Engine) decorateTask(t domain.Task) domain.Task {
	if t.State != domain.TaskRunning {
		return t
	}
	if l, ok := e.tasks.peek(t.ID); ok {
		if l.activity != "" {
			t.Activity = l.activity
		}
		t.Steps += l.steps
		if l.approval != "" {
			t.State, t.ApprovalID = domain.TaskWaiting, domain.Ptr(l.approval)
		}
	}
	if a := e.existingActor(domain.TaskSession(t.WorkerID, t.ID)); a != nil {
		t.CanSteer = a.status().CanSteer
	}
	return t
}

func (e *Engine) Task(ctx context.Context, id string) (domain.Task, error) {
	t, err := e.Store.Task(ctx, id)
	if err != nil {
		return t, err
	}
	return e.decorateTask(t), nil
}

func (e *Engine) Tasks(ctx context.Context, f store.TaskFilter) ([]domain.Task, error) {
	ts, err := e.Store.Tasks(ctx, f)
	for i := range ts {
		ts[i] = e.decorateTask(ts[i])
	}
	return ts, err
}

func (e *Engine) publishTask(t domain.Task) {
	e.Bus.Publish(events.TypeTaskUpdated, e.decorateTask(t))
}

func (e *Engine) taskStep(taskID, activity string, isNew bool) {
	e.tasks.with(taskID, func(l *taskLive) {
		if activity = oneLine(activity); activity != "" {
			l.activity = domain.Truncate(activity, 160)
		}
		if isNew {
			l.steps++
		}
	})
	e.taskChanged(taskID)
}

const taskPubEvery = 500 * time.Millisecond

func (e *Engine) taskChanged(taskID string) {
	wait := time.Duration(-1)
	e.tasks.with(taskID, func(l *taskLive) {
		if l.pubTimer {
			return
		}
		if wait = taskPubEvery - time.Since(l.lastPub); wait < 0 {
			wait = 0
		}
		l.pubTimer = true
	})
	if wait < 0 {
		return
	}
	time.AfterFunc(wait, func() {
		if _, ok := e.tasks.peek(taskID); !ok {
			return
		}
		e.tasks.with(taskID, func(l *taskLive) { l.pubTimer, l.lastPub = false, time.Now() })
		e.tasks.beforeActorMu.Lock()
		defer e.tasks.beforeActorMu.Unlock()
		e.publishOrDropLocked(taskID)
	})
}

func (e *Engine) publishOrDropLocked(taskID string) {
	if t, err := e.Store.Task(context.Background(), taskID); err == nil && !t.Ended() {
		e.publishTask(t)
	} else {
		e.tasks.drop(taskID)
	}
}

func (e *Engine) taskApproval(taskID string, r domain.ApprovalRequest) {
	e.tasks.with(taskID, func(l *taskLive) {
		if r.State == domain.ApprovalPending {
			l.approval = r.ID
		} else if l.approval == r.ID {
			l.approval = ""
		}
	})
	e.taskChanged(taskID)
	go e.dispatchTasks()
}
