package acorntools_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// An old value stays with its date, and with who said it: also then its
// words are the words of others.
func TestAnOldValueHasADate(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	a.Approvals.Safety.Turn = func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: b.ID, UserSaid: []string{"hi"}}
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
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
	if want := "until " + today + " (says Pool <pool@example.com>): Swim class is on Friday\nuntil " + today + ": Swim class is on Tuesday"; m.Past != want {
		t.Fatalf("%q", m.Past)
	}
	if from, _ := a.Approvals.Reading(ctx, b.ID, ""); len(from) != 0 {
		t.Fatal(from)
	}
	out := text(call(t, ctx, search, b.ID, map[string]any{"query": "Tuesday"}))
	if !strings.Contains(out, `"earlier"`) || !strings.Contains(out, "Sunday") {
		t.Fatal(out)
	}
	if from, _ := a.Approvals.Reading(ctx, b.ID, ""); len(from) != 1 || !strings.Contains(from[0], "pool@example.com") {
		t.Fatalf("no mark: %v", from)
	}
	// In the app: another value is kept, taking something out is not.
	age(m.ID, 1)
	less := "Swim class"
	if m, _ = a.Memory.Update(ctx, m.ID, &less, nil, nil); strings.Contains(m.Past, "Sunday") {
		t.Fatal(m.Past)
	}
}
