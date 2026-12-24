package acorntools_test

import (
	"testing"

	"acorn/internal/domain"
)

func TestBotUpdateIsInTheHistory(t *testing.T) {
	a, ctx := setup(t)
	boss := mkBot(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true})
	worker := mkBot(t, a, ctx, "Worker", domain.BotPermissions{})
	auto := domain.PresetAutonomous
	if _, err := a.Bots.Update(ctx, boss.ID, domain.BotInput{ApprovalPreset: &auto}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateRule(ctx, domain.ApprovalRule{ID: "r1", Match: domain.RuleMatch{Server: "acorn", Tool: "bot_update"},
		Action: domain.ActionAllow, CreatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, boss.ID)
	if r := call(t, ctx, find(ts, "bot_update"), boss.ID, map[string]any{"bot": worker.Handle, "instructions": "Work faster."}); r.IsError {
		t.Fatal(text(r))
	}
	vs, err := a.Bots.InstructionHistory(ctx, worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if vs[0].Text != "Work faster." || vs[0].Author.Kind != domain.AuthorBot || vs[0].Author.Name != "Boss" {
		t.Fatalf("newest: %+v", vs[0])
	}
}
