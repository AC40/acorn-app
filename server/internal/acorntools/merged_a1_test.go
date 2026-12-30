package acorntools_test

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func TestOneToolSearchesAndReadsTheHistory(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	for i := range 8 {
		say(t, a, ctx, b, "message "+string(rune('a'+i))+" about the wifi")
	}
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	same := func(x args, old string, y args) string {
		return sameAnswer(t, ctx, ts, b.ID, "search_history", x, old, y)
	}
	if out := same(args{"around": 6}, "read_history", args{"seq": 6}); !strings.HasPrefix(out, "#1 · ") || !strings.Contains(out, "#11 · ") {
		t.Errorf("around 6:\n%s", out)
	}
	same(args{"around": 6, "query": "wifi"}, "read_history", args{"seq": 6})
	same(args{"around": 6, "limit": 4}, "read_history", args{"seq": 6, "before": 2, "after": 2})
	same(args{"around": 6, "before": 1, "after": 0}, "read_history", args{"seq": 6, "before": 1, "after": 0})
	if out := same(args{"around": 900}, "read_history", args{"seq": 900}); !strings.Contains(out, "nothing to read around #900") {
		t.Error(out)
	}
	search := text(call(t, ctx, find(ts, "search_history"), b.ID, args{"query": "wifi", "around": 0, "limit": 3}))
	if strings.Count(search, "[[wifi]]") != 3 {
		t.Errorf("a search with around 0:\n%s", search)
	}
}

func TestOneToolListsAndReadsTasks(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	same := func(x args, old string, y args) string {
		return sameAnswer(t, ctx, ts, b.ID, "task_read", x, old, y)
	}
	same(args{}, "task_list", args{})
	call(t, ctx, find(ts, "task_start"), b.ID, args{"title": "Trains", "prompt": "compare"})
	var id string
	until(t, "end of the task", func() bool {
		all, _ := a.Engine.Tasks(context.WithoutCancel(ctx), store.TaskFilter{OwnerID: b.ID})
		if len(all) == 1 {
			id = all[0].ID
		}
		return len(all) == 1 && all[0].Ended()
	})
	if out := same(args{"id": "", "state": "ended"}, "task_list", args{"state": "ended"}); !strings.Contains(out, "Trains") || strings.Contains(out, "compare") {
		t.Errorf("the list: %s", out)
	}
	same(args{"state": "open"}, "task_list", args{"state": "open"})
	if out := text(call(t, ctx, find(ts, "task_read"), b.ID, args{"id": id})); !strings.Contains(out, `"prompt": "compare"`) {
		t.Errorf("the task: %s", out)
	}
}

func TestOneToolListsAndReadsSkills(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	if _, err := a.Skills.Create(ctx, "---\nname: weekly-report\ndescription: How to write it.\n---\nStart with numbers.", "bot"); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	if out := sameAnswer(t, ctx, ts, b.ID, "skill_read", args{}, "skills_list", args{}); !strings.Contains(out, `"weekly-report"`) || strings.Contains(out, "Start with") {
		t.Errorf("the list: %s", out)
	}
	if out := text(call(t, ctx, find(ts, "skill_read"), b.ID, args{"name": "$weekly-report"})); !strings.Contains(out, "Start with numbers") {
		t.Errorf("the skill: %s", out)
	}
}
