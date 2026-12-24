package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

// taskScript answers in a chat, and in a task waits when the prompt says so.
func taskScript(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	text, answer := fakeruntime.PromptText(req), "chat answer"
	if r.Config().Env["ACORN_TASK_ID"] != "" {
		answer = "task answer"
		if strings.Contains(text, "WAIT") {
			select {
			case <-r.CancelCh():
				return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
			case <-ctx.Done():
				return runtime.TurnResult{}, ctx.Err()
			}
		}
	}
	r.Say(answer)
	return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: answer}, nil
}

func (h *harness) waitTask(id, state string) domain.Task {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var t domain.Task
		h.do("GET", "/api/tasks/"+id, nil, 200, &t)
		if t.State == state {
			return t
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("task is %s, not %s", t.State, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTasksAPI(t *testing.T) {
	h := newHarness(t, taskScript)
	b := h.createBot("Ada", nil)
	other := h.createBot("Bob", nil)

	// Bad input is told clearly.
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "  "}, 400, nil)
	h.do("POST", "/api/tasks", map[string]any{"botId": "nope", "prompt": "x"}, 404, nil)
	h.do("GET", "/api/tasks?state=odd", nil, 400, nil)
	h.do("GET", "/api/tasks?botId=nope", nil, 404, nil)
	h.do("GET", "/api/tasks/nope", nil, 404, nil)
	h.do("POST", "/api/tasks/nope/stop", nil, 404, nil)
	h.do("POST", "/api/tasks/nope/retry", nil, 404, nil)
	h.do("DELETE", "/api/tasks/nope", nil, 404, nil)
	h.do("POST", "/api/tasks/stop", map[string]any{}, 400, nil)
	h.do("POST", "/api/tasks/stop", map[string]any{"botId": "nope"}, 404, nil)

	// "Run in background" gives a task with a title, a card and a thread.
	var task domain.Task
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "Compare train prices"}, 201, &task)
	if task.OwnerID != b.ID || task.StartedBy != "user" || task.Title == "" || task.ThreadID == "" {
		t.Fatalf("task %+v", task)
	}
	done := h.waitTask(task.ID, domain.TaskDone)
	if domain.Deref(done.Result) != "task answer" {
		t.Fatalf("result %q", domain.Deref(done.Result))
	}
	h.waitItems(b.ThreadID, hasKind(domain.KindTasks, 1))
	h.waitItems(task.ThreadID, hasKind(domain.KindAssistantMessage, 1))

	// A message in the thread of the task goes on with it.
	h.do("POST", "/api/threads/"+task.ThreadID+"/messages", map[string]any{"text": "and by bus?"}, 201, nil)
	h.waitItems(task.ThreadID, hasKind(domain.KindAssistantMessage, 2))
	h.waitTask(task.ID, domain.TaskDone)

	// Lists by bot and state; stop one, stop all.
	var one, two domain.Task
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "WAIT one"}, 201, &one)
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "WAIT two"}, 201, &two)
	h.waitTask(one.ID, domain.TaskRunning)
	h.waitTask(two.ID, domain.TaskRunning)
	for path, want := range map[string]int{"?botId=" + b.ID: 3, "?state=open": 2, "?state=ended&botId=" + b.ID: 1, "?botId=" + other.ID: 0, "?limit=1": 1} {
		var ts []domain.Task
		h.do("GET", "/api/tasks"+path, nil, 200, &ts)
		if len(ts) != want {
			t.Errorf("%s: %d tasks, want %d", path, len(ts), want)
		}
	}
	h.do("POST", "/api/tasks/"+one.ID+"/stop", nil, 200, nil)
	if s := h.waitTask(one.ID, domain.TaskStopped); s.StoppedBy != "user" {
		t.Fatalf("stopped by %q", s.StoppedBy)
	}
	var n struct{ Stopped int }
	h.do("POST", "/api/tasks/stop", map[string]any{"botId": b.ID}, 200, &n)
	if n.Stopped != 1 {
		t.Fatalf("stopped %d", n.Stopped)
	}
	h.waitTask(two.ID, domain.TaskStopped)

	// Retry runs again; delete takes the task and its thread away.
	h.do("POST", "/api/tasks/"+one.ID+"/retry", nil, 200, nil)
	h.waitTask(one.ID, domain.TaskRunning)
	h.do("DELETE", "/api/tasks/"+one.ID, nil, 204, nil)
	h.do("GET", "/api/tasks/"+one.ID, nil, 404, nil)
	h.do("GET", "/api/threads/"+one.ThreadID+"/items", nil, 404, nil)
}
