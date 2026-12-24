package acorntools_test

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/skills"
)

func TestSkillTools(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Skilled", domain.BotPermissions{})
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)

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
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Careful", domain.BotPermissions{})
	preset := domain.PresetCareful
	if _, err := a.Bots.Update(ctx, b.ID, domain.BotInput{ApprovalPreset: &preset}); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	done := make(chan string, 1)
	go func() {
		r := call(t, ctx, find(ts, "skill_create"), b.ID, map[string]any{"content": "---\nname: x\ndescription: y\n---\n"})
		done <- text(r)
	}()
	var pending []domain.ApprovalRequest
	for i := 0; i < 200 && len(pending) == 0; i++ {
		pending, _ = a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10)
		if len(pending) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(pending) != 1 || pending[0].Tool != "skill_create" || domain.Deref(pending[0].Preview) != "skill x" {
		t.Fatalf("approval %+v", pending)
	}
	if _, err := a.Approvals.Decide(ctx, pending[0].ID, "deny", "", "test"); err != nil {
		t.Fatal(err)
	}
	if got := <-done; !strings.Contains(got, "did not allow") {
		t.Fatalf("after deny: %s", got)
	}
	if _, err := a.Skills.Get(ctx, "x"); err == nil {
		t.Fatal("denied skill was saved")
	}
}
