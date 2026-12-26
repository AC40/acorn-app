package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

// taskScript answers in a chat, and in a task waits when the prompt says so.
func taskScript(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	text, answer := fakeruntime.PromptText(req), "chat answer"
	if fakeruntime.SessionOf(r.Config()).TaskID() != "" {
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

func (h *harness) waitTask(id string, state domain.TaskState) (task domain.Task) {
	h.t.Helper()
	h.until("the task to be "+string(state), func() bool {
		task = domain.Task{}
		h.do("GET", "/api/tasks/"+id, nil, 200, &task)
		return task.State == state
	})
	return task
}

func TestTasksAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, taskScript)
	b := h.createBot("Ada", nil)
	other := h.createBot("Bob", nil)

	// Bad input is told clearly.
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "  "}, 400, nil)
	h.do("POST", "/api/tasks", map[string]any{"botId": "nope", "prompt": "x"}, 404, nil)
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

	// Lists by bot; stop one, stop all.
	var one, two domain.Task
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "WAIT one"}, 201, &one)
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "WAIT two"}, 201, &two)
	h.waitTask(one.ID, domain.TaskRunning)
	h.waitTask(two.ID, domain.TaskRunning)
	for path, want := range map[string]int{"?botId=" + b.ID: 3, "?botId=" + other.ID: 0, "?limit=1": 1} {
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

// A task is given the same uploads as a message: they must exist, and what
// the server knows of a file counts, not what the client says.
func TestTaskAttachmentsAreRealUploads(t *testing.T) {
	t.Parallel()
	h := newHarness(t, taskScript)
	b := h.createBot("Ada", nil)
	made := map[string]any{"id": "nope", "name": "report.pdf", "size": 5, "url": "/anything"}
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "x", "attachments": []any{made}}, 400, nil)

	var up domain.AttachmentRef
	h.upload("notes.txt", "hello", 201, &up)
	var task domain.Task
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "Read it", "attachments": []any{map[string]any{"id": up.ID, "name": "other.pdf"}}}, 201, &task)
	items := h.waitItems(task.ThreadID, hasKind(domain.KindUserMessage, 1))
	var d domain.UserMessageData
	if err := json.Unmarshal(items[0].Data, &d); err != nil || len(d.Attachments) != 1 || d.Attachments[0] != up {
		t.Fatalf("attachments %+v, want %+v", d.Attachments, up)
	}
}

func TestTaskWhoseUsageCannotBeReadIsAFault(t *testing.T) {
	t.Parallel()
	h := newHarness(t, taskScript)
	b := h.createBot("Ada", nil)
	var task domain.Task
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "x"}, 201, &task)
	h.waitTask(task.ID, domain.TaskDone)
	if _, err := h.app.Store.DB().Exec(`ALTER TABLE usage_records RENAME TO usage_records_away`); err != nil {
		t.Fatal(err)
	}
	h.do("GET", "/api/tasks/"+task.ID, nil, 500, nil)
}
