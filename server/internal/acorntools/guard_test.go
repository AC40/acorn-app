package acorntools_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type some []tools.Tool

func (s some) ToolsFor(context.Context, string) ([]tools.Tool, error) { return s, nil }

func TestAnswersOfOthersAreMarked(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer          tools.Answer
		fails, isMarked bool
	}{
		"says nothing":    {"", false, true},
		"others":          {tools.Others, false, true},
		"kept":            {tools.Kept, false, false},
		"clean":           {tools.Clean, false, false},
		"handled by tool": {tools.HandledByTool, false, false},
		"an error to fix": {tools.Others, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, ctx := setup(t)
			b := mkBot(t, a, ctx, "Ann", domain.BotPermissions{})
			ts, err := a.Tools.Guard(some{{Name: "look", Title: "Look around", Answer: c.answer,
				Handler: func(context.Context, tools.Call) (tools.Result, error) {
					r := tools.Text("A trip to Berlin in May")
					r.IsError = c.fails
					return r, nil
				}}}).ToolsFor(ctx, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			out := text(call(t, ctx, &ts[0], b.ID, nil))
			if !strings.Contains(out, "A trip to Berlin in May") {
				t.Errorf("the answer is changed: %s", out)
			}
			marks, err := a.Store.OutsideMarks(ctx, domain.ChatSession(b.ID), time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if fenced := strings.Contains(out, `<outside-data source="Look around"`); fenced != c.isMarked || (len(marks) == 1) != c.isMarked {
				t.Errorf("fenced %v, marks %+v, want %v", fenced, marks, c.isMarked)
			}
		})
	}
}
