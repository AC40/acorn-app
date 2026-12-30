package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

func TestAStepSaysWhichPartOfAMergedToolRan(t *testing.T) {
	t.Parallel()
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	calls := []struct {
		first, last runtime.ToolCall
		tool, title string
	}{
		{runtime.ToolCall{Title: "search_history", Tool: "search_history", Input: raw(`{}`)}, runtime.ToolCall{Input: raw(`{"around":7}`)}, "read_history", "read_history"},
		{runtime.ToolCall{Title: "search_history", Tool: "search_history", Input: raw(`{"query":"x"}`)}, runtime.ToolCall{}, "search_history", "search_history"},
		{runtime.ToolCall{Title: "task_read", Tool: "task_read", Input: raw(`{}`)}, runtime.ToolCall{}, "task_list", "task_list"},
		{runtime.ToolCall{Title: "task_read", Tool: "task_read"}, runtime.ToolCall{Title: "task_read", Tool: "task_read", Input: raw(`{"id":"1"}`)}, "task_read", "task_read"},
		{runtime.ToolCall{Title: "Looking back", Tool: "search_history", Input: raw(`{"around":7}`)}, runtime.ToolCall{Tool: "search_history"}, "read_history", "Looking back"},
		{runtime.ToolCall{Title: "read_history", Tool: "read_history", Input: raw(`{"seq":7}`)}, runtime.ToolCall{}, "read_history", "read_history"},
		{runtime.ToolCall{Title: "search_history", Tool: "search_history", Server: "other", Input: raw(`{"around":7}`)}, runtime.ToolCall{}, "search_history", "search_history"},
	}
	e := newEnv(t, func(_ context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		for i, c := range calls {
			for j, tc := range []runtime.ToolCall{c.first, c.last} {
				tc.ID, tc.Kind, tc.Status = string(rune('a'+i)), "acorn", []string{"in_progress", "completed"}[j]
				if c.first.Server != "" {
					tc.Server = c.first.Server
				} else if tc.Tool != "" {
					tc.Server = "acorn"
				}
				r.Host().Emit(tc)
			}
		}
		r.Say("done")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
	})
	b := e.bot("ann", domain.BotPermissions{})
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the end", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	i := 0
	for _, it := range e.items(b) {
		if it.Kind != domain.KindToolCall {
			continue
		}
		var d domain.ToolCallData
		_ = json.Unmarshal(it.Data, &d)
		if c := calls[i]; domain.Deref(d.Tool) != c.tool || d.Title != c.title || domain.Deref(it.Text) != c.title || !strings.Contains("completed", d.Status) {
			t.Errorf("call %d is kept as %s, %q, %q", i, domain.Deref(d.Tool), d.Title, domain.Deref(it.Text))
		}
		i++
	}
	if i != len(calls) {
		t.Errorf("%d steps, want %d", i, len(calls))
	}
}
