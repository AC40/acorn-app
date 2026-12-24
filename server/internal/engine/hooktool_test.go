package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

// An agent that asks through "acorn hook" is held to the same rules.
func TestCheckTool(t *testing.T) {
	var e *env
	var b domain.Bot
	var got []string
	in := func(s string) json.RawMessage { return domain.MustJSON(map[string]string{"command": s}) }
	calls := []engine.ToolCheck{
		{Tool: "Bash", ID: "1", Input: in("ls -la")},
		{Tool: "Bash", ID: "2", Input: in("git push origin main")},
		{Tool: "Bash", ID: "3", Input: in("bash -i")},
		{Tool: "update_plan", ID: "4", Input: json.RawMessage(`{}`)},
		{Tool: "mcp__acorn__memory_save", ID: "5", Input: json.RawMessage(`{}`)},
		{Tool: "apply_patch", ID: "6", Cwd: "/w", Input: in("*** Begin Patch\n*** Add File: a.txt\n+x\n*** Delete File: old/b.txt\n*** End Patch")},
	}
	e = newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		for _, c := range calls {
			ok, why := e.eng.CheckTool(ctx, b.ID, c)
			got = append(got, fmt.Sprint(ok, " ", why))
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
	})
	e.fake.Review = func(p string) string {
		if !strings.Contains(p, "/w/old/b.txt") {
			t.Errorf("reviewed: %s", p)
		}
		return `{"decision":"deny","reason":"Nobody asked to delete it."}`
	}
	b = e.bot("cody", domain.BotPermissions{Shell: true})
	rule := domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Kind: "execute", Pattern: "git push *"}, Action: domain.ActionDeny, Description: "no push", CreatedAt: domain.Now()}
	if err := e.store.CreateRule(e.ctx, rule); err != nil {
		t.Fatal(err)
	}
	if ok, why := e.eng.CheckTool(e.ctx, b.ID, calls[0]); ok || why == "" {
		t.Fatal("a call without a turn was allowed")
	}
	e.send(b, engine.MessageInput{Text: "go"})
	e.waitFor("the end", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	for i, want := range []string{"true ", "false This action was not allowed", "false Do not open", "true ", "true ", "false Acorn's safety check stopped"} {
		if len(got) <= i || !strings.HasPrefix(got[i], want) {
			t.Errorf("call %d: %q, want %q", i+1, got, want)
		}
	}
	// The agent has read the reason: no second message about it.
	if n := len(e.fake.Last().Prompts()); n != 1 {
		t.Errorf("%d prompts", n)
	}
}
