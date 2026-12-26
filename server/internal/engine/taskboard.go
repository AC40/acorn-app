package engine

import (
	"context"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// What is live of the background tasks, and how clients see it.

// taskBoard is the live side of the tasks.
type taskBoard struct {
	// mu makes changes of task states one at a time. It is taken before the
	// lock of an actor, never after it.
	mu sync.Mutex

	liveMu sync.Mutex
	live   map[string]*taskLive
}

type taskLive struct {
	activity string
	steps    int
	approval string             // the pending approval request
	stopBy   string             // who asked to stop it
	retry    bool               // started again by hand (not after a restart)
	late     *input             // an answer of the user that came after the task ended
	cancel   context.CancelFunc // ends a command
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

// decorateTask fills in the live fields.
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

// Task returns a task with its live state.
func (e *Engine) Task(ctx context.Context, id string) (domain.Task, error) {
	t, err := e.Store.Task(ctx, id)
	if err != nil {
		return t, err
	}
	return e.decorateTask(t), nil
}

// Tasks lists tasks with their live state.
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

// taskStep notes what a task does now.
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

// taskChanged tells the clients that something live changed, at most twice a
// second for one task.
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
			return // it ended; its final state is out already
		}
		e.tasks.with(taskID, func(l *taskLive) { l.pubTimer, l.lastPub = false, time.Now() })
		// An ended task can start again at this moment, and the answer of the user
		// that it starts with is in its live state.
		e.tasks.mu.Lock()
		defer e.tasks.mu.Unlock()
		if t, err := e.Store.Task(context.Background(), taskID); err == nil && !t.Ended() {
			e.publishTask(t)
		} else {
			e.tasks.drop(taskID)
		}
	})
}

// taskApproval notes that a task waits for the user, or no longer does.
func (e *Engine) taskApproval(taskID string, r domain.ApprovalRequest) {
	e.tasks.with(taskID, func(l *taskLive) {
		if r.State == domain.ApprovalPending {
			l.approval = r.ID
		} else if l.approval == r.ID {
			l.approval = ""
		}
	})
	e.taskChanged(taskID)
	go e.dispatchTasks() // a waiting task leaves its place to the next one
}
