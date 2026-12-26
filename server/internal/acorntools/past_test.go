package acorntools_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/domain"
)

// An old value stays with its date, and with who said it: also then its
// words are the words of others.
func TestAnOldValueHasADate(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{"hi"}}
	})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	search := find(ts, "memory_search")
	age := func(id string, days int) {
		m, err := a.Memory.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		m.UpdatedAt = m.UpdatedAt.AddDate(0, 0, -days)
		if err := a.Store.UpdateMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := a.Memory.Save(ctx, b.ID, "", "Swim class is on Tuesday", domain.SourceBot)
	age(m.ID, 60)
	r, _ := a.Memory.Correct(ctx, m.ID, "Swim class is on Friday", "Pool <pool@example.com>")
	age(r.ID, 30)
	if m, _ = a.Memory.Correct(ctx, m.ID, "Swim class is on Sunday", ""); m.Source != domain.SourceBot {
		t.Fatalf("%+v", m)
	}
	today := time.Now().UTC().Format("2 Jan 2006")
	if want := (domain.Past{{Until: today, SaidBy: "Pool <pool@example.com>", Text: "Swim class is on Friday"}, {Until: today, Text: "Swim class is on Tuesday"}}); !slices.Equal(m.Past, want) {
		t.Fatalf("%q", m.Past)
	}
	if from, _ := a.Approvals.Reading(ctx, b.ID, ""); len(from) != 0 {
		t.Fatal(from)
	}
	out := text(call(t, ctx, search, b.ID, map[string]any{"query": "Tuesday"}))
	if !strings.Contains(out, `"earlier"`) || !strings.Contains(out, "Sunday") {
		t.Fatal(out)
	}
	if from, _ := a.Approvals.Reading(ctx, b.ID, ""); len(from) != 1 || !strings.Contains(from[0].Name(), "pool@example.com") {
		t.Fatalf("no mark: %v", from)
	}
	// In the app: another value is kept, taking something out is not.
	age(m.ID, 1)
	less := "Swim class"
	if m, _ = a.Memory.Update(ctx, m.ID, &less, nil, nil); len(m.Past) != 2 {
		t.Fatalf("%q", m.Past)
	}
}
