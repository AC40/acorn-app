package engine_test

import (
	"context"
	"encoding/json"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/tools"
)

func TestRulesDecideAboutToolsOfOtherServers(t *testing.T) {
	t.Parallel()
	rule := func(server, tool string, action domain.RuleAction) *domain.ApprovalRule {
		return &domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Kind: "mcp", Server: server, Tool: tool}, Action: action, Description: "x", CreatedAt: domain.Now()}
	}
	known := runtime.ToolCall{ID: "x", Title: "create_issue", Kind: "mcp", Server: "github", Tool: "create_issue"}
	unclear := runtime.ToolCall{ID: "x", Title: "Run mcp_github_create_issue", Kind: "other", Tool: "mcp_github_create_issue"}
	unclearAcorn := runtime.ToolCall{ID: "x", Title: "Run mcp_acorn_routine_list", Kind: "other", Tool: "mcp_acorn_routine_list"}
	for name, c := range map[string]struct {
		call   runtime.ToolCall
		preset domain.Preset
		rule   *domain.ApprovalRule
		want   string
	}{
		"allowed":                               {known, domain.PresetCareful, rule("github", "create_issue", domain.ActionAllow), "allow"},
		"asked":                                 {known, domain.PresetCareful, nil, "card"},
		"asked by a rule":                       {known, domain.PresetAutonomous, rule("github", "create_issue", domain.ActionAsk), "card"},
		"denied":                                {known, domain.PresetAutonomous, rule("github", "create_issue", domain.ActionDeny), "reject"},
		"unclear, with a rule that allows":      {unclear, domain.PresetAutonomous, rule("github", "create_issue", domain.ActionAllow), "card"},
		"unclear, with a rule that denies":      {unclear, domain.PresetAutonomous, rule("github", "create_issue", domain.ActionDeny), "card"},
		"unclear, with a rule for Acorn":        {unclearAcorn, domain.PresetAutonomous, rule("acorn", "*", domain.ActionAllow), "card"},
		"unclear, denied by its own name":       {unclear, domain.PresetAutonomous, &domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Tool: "mcp_github_create_issue"}, Action: domain.ActionDeny, Description: "x", CreatedAt: domain.Now()}, "reject"},
		"Acorn's own tools check by themselves": {runtime.ToolCall{ID: "x", Kind: "acorn", Server: "acorn", Tool: "memory"}, domain.PresetCareful, nil, "allow"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, fakeruntime.ToolWithPermission(c.call))
			b := e.bot("ann", domain.BotPermissions{})
			if err := e.store.UpdateBot(e.ctx, b.ID, func(b *domain.Bot) error { b.ApprovalPreset = c.preset; return nil }); err != nil {
				t.Fatal(err)
			}
			if c.rule != nil {
				if err := e.store.CreateRule(e.ctx, *c.rule); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "go"}); err != nil {
				t.Fatal(err)
			}
			if c.want == "card" {
				if card := e.card(); card.Tool != c.call.Tool {
					t.Errorf("the card is for %q", card.Tool)
				}
				return
			}
			e.waitFor("the end", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
			if want := map[string]string{"allow": "allowed:allow", "reject": "denied:reject"}[c.want]; e.lastAssistant(b) != want {
				t.Errorf("got %q, want %q", e.lastAssistant(b), want)
			}
		})
	}
}

func TestHooksKnowEveryFormOfAToolName(t *testing.T) {
	t.Parallel()
	var e *env
	var b domain.Bot
	got := map[string]bool{}
	names := map[string]bool{
		"mcp__acorn__memory":        true,
		"mcp__acorn___put":          true,
		"mcp__acorn___other":        false,
		"mcp__my_files__put":        true,
		"mcp__my-files__put":        true,
		"mcp__acorn__x__memory":     false,
		"mcp_acorn_memory":          false,
		"mcp__github__create_issue": false,
	}
	cfg := engine.Config{
		Tools: func(context.Context, string) ([]tools.Tool, error) {
			return []tools.Tool{{Name: "memory", Always: true}}, nil
		},
		ConnectionTools: func(context.Context, string) []string { return []string{"put"} },
	}
	e = newEnvCfg(t, func(ctx context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		for name := range names {
			got[name], _ = e.eng.CheckTool(ctx, domain.ChatSession(b.ID), engine.ToolCheck{Tool: name, ID: name, Input: json.RawMessage(`{}`)})
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
	}, nil, cfg)
	b = e.bot("cody", domain.BotPermissions{})
	for _, name := range []string{"Acorn", "My-Files"} {
		if err := e.store.CreateConnection(e.ctx, domain.Connection{ID: domain.NewID(), ConnectionInput: domain.ConnectionInput{Name: name, Transport: "http", URL: domain.Ptr("http://x.test")}, CreatedAt: domain.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"mcp", "other"} {
		if err := e.store.CreateRule(e.ctx, domain.ApprovalRule{ID: domain.NewID(), Match: domain.RuleMatch{Kind: kind}, Action: domain.ActionDeny, Description: "nothing else", CreatedAt: domain.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	e.send(b, engine.MessageInput{Text: "go"})
	e.waitFor("the end", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 })
	for name, want := range names {
		if got[name] != want {
			t.Errorf("%s: allowed %v, want %v", name, got[name], want)
		}
	}
	own := e.fake.Last().Config().MCPServers[0]
	if len(own.Tools) != 1 || len(own.Loaded) != 1 || own.Loaded[0] != "memory" {
		t.Errorf("the session knows the tools %v, loaded %v", own.Tools, own.Loaded)
	}
}
