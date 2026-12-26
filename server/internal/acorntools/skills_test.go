package acorntools_test

import (
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/skills"
)

func TestSkillTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Skilled", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)

	if r := call(t, ctx, find(ts, "skills_list"), b.ID, map[string]any{}); r.IsError || !strings.Contains(text(r), "No skills") {
		t.Fatalf("empty list: %s", text(r))
	}
	content := "---\nname: weekly-report\ndescription: Write the weekly report.\n---\n\nUse three bullet points.\n"
	r := call(t, ctx, find(ts, "skill_create"), b.ID, map[string]any{"content": content})
	if r.IsError || !strings.Contains(text(r), "weekly-report") {
		t.Fatalf("create: %s", text(r))
	}
	s, err := a.Skills.Get(ctx, "weekly-report")
	if err != nil || s.Source != skills.SourceBot {
		t.Fatalf("stored %+v %v", s, err)
	}
	if r := call(t, ctx, find(ts, "skill_create"), b.ID, map[string]any{"content": content}); !r.IsError || !strings.Contains(text(r), "already exists") {
		t.Fatalf("duplicate: %s", text(r))
	}
	if r := call(t, ctx, find(ts, "skill_create"), b.ID, map[string]any{"content": "no frontmatter"}); !r.IsError {
		t.Fatalf("invalid accepted: %s", text(r))
	}
	r = call(t, ctx, find(ts, "skill_read"), b.ID, map[string]any{"name": "$weekly-report"})
	if r.IsError || !strings.Contains(text(r), "Use three bullet points.") || !strings.Contains(text(r), s.Path) {
		t.Fatalf("read: %s", text(r))
	}
	if r := call(t, ctx, find(ts, "skill_read"), b.ID, map[string]any{"name": "nope"}); !r.IsError {
		t.Fatalf("read missing: %s", text(r))
	}
	if r := call(t, ctx, find(ts, "skills_list"), b.ID, map[string]any{}); !strings.Contains(text(r), `"name": "weekly-report"`) {
		t.Fatalf("list: %s", text(r))
	}
}

func TestSkillCreateAsksInCareful(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBotWith(t, a, ctx, "Careful", domain.BotPermissions{}, domain.PresetCareful)
	r := during(t, a, ctx, b, "skill_create", map[string]any{"content": "---\nname: x\ndescription: y\n---\n"}, func(r domain.ApprovalRequest) {
		if r.Tool != "skill_create" || domain.Deref(r.Preview) != "skill x" {
			t.Errorf("card %+v", r)
		}
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionDeny})
	})
	if !r.IsError || !strings.Contains(text(r), "did not allow") {
		t.Fatalf("after deny: %s", text(r))
	}
	if _, err := a.Skills.Get(ctx, "x"); err == nil {
		t.Fatal("denied skill was saved")
	}
}
