package api_test

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

// What only a bot's own chat can do is refused, or answered with nothing, in
// the thread of a task and of a side question.
func TestTaskAndSideThreadsRefuseWhatOnlyChatsCan(t *testing.T) {
	t.Parallel()
	h := newHarness(t, taskScript)
	b := h.createBot("Ada", nil)
	var task domain.Task
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "Compare train prices"}, 201, &task)
	h.waitTask(task.ID, domain.TaskDone)
	var side struct {
		Side domain.SideChat `json:"side"`
	}
	h.do("POST", "/api/bots/"+b.ID+"/side", map[string]any{"text": "a question"}, 201, &side)

	for _, c := range []struct{ thread, queueCode string }{
		{task.ThreadID, "task_queue"},
		{side.Side.ThreadID, "side_queue"},
	} {
		var sug struct {
			Text string `json:"text"`
		}
		h.do("POST", "/api/threads/"+c.thread+"/suggestion", nil, 200, &sug)
		if sug.Text != "" {
			t.Errorf("suggestion %q", sug.Text)
		}
		var e apiErr
		h.do("PUT", "/api/threads/"+c.thread+"/queue", map[string]any{"itemIds": []string{}}, 409, &e)
		if e.Error.Code != c.queueCode {
			t.Errorf("queue: %+v", e)
		}
		h.do("DELETE", "/api/threads/"+c.thread+"/queue/nope", nil, 409, nil)
	}
	var out struct {
		Cancelled bool `json:"cancelled"`
	}
	h.do("POST", "/api/threads/"+task.ThreadID+"/cancel", nil, 200, &out)
	if out.Cancelled {
		t.Error("a task that has ended was cancelled")
	}
}

// The bot of a chat, and the first bot of a group, suggest what the user
// could write next.
func TestSuggestionFollowsTheAnswerInChatAndGroup(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(_ context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "send next") {
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "Yes, book it"}, nil
		}
		r.Say("Shall I book the 9:00 train?")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	a, b := h.createBot("Ada", nil), h.createBot("Bob", nil)
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"memberIds": []string{a.ID, b.ID}}, 201, &g)
	for _, c := range []struct {
		thread  string
		message map[string]any
	}{
		{a.ThreadID, map[string]any{"text": "Find a train"}},
		{g.ThreadID, map[string]any{"text": "@Ada find a train", "mentions": []map[string]any{{"kind": "bot", "id": a.ID, "label": "Ada"}}}},
	} {
		h.do("POST", "/api/threads/"+c.thread+"/messages", c.message, 201, nil)
		h.waitItems(c.thread, hasKind(domain.KindTurnSummary, 1))
		var sug engine.Suggestion
		h.do("POST", "/api/threads/"+c.thread+"/suggestion", nil, 200, &sug)
		if sug.Text != "Yes, book it" || sug.ItemID == "" {
			t.Errorf("suggestion %+v", sug)
		}
	}
}
