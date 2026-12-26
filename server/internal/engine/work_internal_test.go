package engine

import (
	"testing"

	"acorn/internal/domain"
)

// The user said yes to an action, it failed, and they said no to the same
// action a second time. The first one ran.
func TestARefusalCountsForTheStepItWasAskedFor(t *testing.T) {
	t.Parallel()
	step := func(id, title, status string) domain.Item {
		st := domain.ItemError
		if status == "completed" {
			st = domain.ItemDone
		}
		return domain.Item{ID: id, Kind: domain.KindToolCall, Status: st,
			Data: domain.MustJSON(domain.ToolCallData{ToolCallID: id, Title: title, Kind: "execute", Status: status})}
	}
	card := func(title string, state domain.ApprovalState) domain.Item {
		return domain.Item{ID: "card", Kind: domain.KindApproval, Data: domain.MustJSON(domain.ApprovalRequest{Title: title, State: state})}
	}
	const pub = "npm publish"
	for name, c := range map[string]struct {
		items       []domain.Item
		ran, notRun int
	}{
		"allowed and failed, then denied": {[]domain.Item{step("1", pub, "failed"), card(pub, domain.ApprovalAllowed), step("2", pub, "failed"), card(pub, domain.ApprovalDenied)}, 1, 1},
		"denied, then allowed":            {[]domain.Item{step("1", pub, "failed"), card(pub, domain.ApprovalDenied), step("2", pub, "failed"), card(pub, domain.ApprovalAllowed)}, 1, 1},
		"asked twice about one step":      {[]domain.Item{step("1", pub, "failed"), card(pub, domain.ApprovalAllowed), card(pub, domain.ApprovalDenied)}, 0, 1},
		"two at once":                     {[]domain.Item{step("1", pub, "failed"), step("2", pub, "failed"), card(pub, domain.ApprovalDenied), card(pub, domain.ApprovalDenied)}, 0, 2},
		"another action":                  {[]domain.Item{step("1", "ls", "failed"), step("2", pub, "failed"), card(pub, domain.ApprovalExpired)}, 1, 1},
	} {
		e := newSafetyEnv(t)
		turn := domain.NewID()
		for i := range c.items {
			it := c.items[i]
			it.ID, it.ThreadID, it.TurnID = "", e.Bot.ThreadID, &turn
			if err := e.Writer.Create(t.Context(), &it); err != nil {
				t.Fatal(err)
			}
		}
		w := e.workOf(t.Context(), e.Bot.ThreadID, []string{turn})
		if len(w.ran) != c.ran || len(w.notRun) != c.notRun {
			t.Errorf("%s: ran %q, did not run %q", name, w.ran, w.notRun)
		}
	}
}
