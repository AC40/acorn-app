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

// What a tool says of its answers decides what is done with them. One that
// says nothing gets everything.
func TestAnswersAreCleanedAndMarked(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer                   tools.Answer
		fails, cleaned, isMarked bool
	}{
		"says nothing":    {"", false, true, true},
		"others":          {tools.Others, false, true, true},
		"others, as now":  {tools.OthersNow, false, false, true},
		"kept":            {tools.Kept, false, true, false},
		"clean":           {tools.Clean, false, false, false},
		"an error to fix": {tools.Others, true, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, ctx := setup(t)
			b := mkBot(t, a, ctx, "Ann", domain.BotPermissions{})
			userAsks(a, b, "Forget Berlin")
			ts, err := a.BotTools.ToolsFor(ctx, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if r := call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"words": []string{"Berlin"}}); r.IsError {
				t.Fatal(text(r))
			}
			ts, err = a.Tools.Guard(some{{Name: "look", Title: "Look around", Answer: c.answer,
				Handler: func(context.Context, tools.Call) (tools.Result, error) {
					r := tools.Text("A trip to Berlin in May")
					r.IsError = c.fails
					return r, nil
				}}}).ToolsFor(ctx, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			out := text(call(t, ctx, &ts[0], b.ID, nil))
			if !strings.Contains(out, "in May") || strings.Contains(out, "Berlin") == c.cleaned {
				t.Errorf("cleaned should be %v: %s", c.cleaned, out)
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
