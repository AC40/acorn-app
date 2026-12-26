package acorntools_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/features"
)

func TestToolsOfFeaturesThatAreOff(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Plain", domain.BotPermissions{})
	has := func(prefix string) bool {
		list, err := a.BotTools.ToolsFor(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, tl := range list {
			if strings.HasPrefix(tl.Name, prefix) {
				return true
			}
		}
		return false
	}
	all := map[string][]string{features.Routines: {"routine_", "event_sources"}, features.Tasks: {"task_"}, features.Pages: {"page_", "data_"},
		features.Skills: {"skill_", "skills_"}, features.Meetings: {"meeting_"}}
	for f, names := range all {
		for _, on := range []bool{false, true} {
			if _, err := features.Set(ctx, a.Store, a.Bus, map[string]bool{f: on}, nil); err != nil {
				t.Fatal(err)
			}
			for _, n := range names {
				if has(n) != on {
					t.Errorf("%s on=%v: %s", f, on, n)
				}
			}
			if !has("memory_") || !has("attach_file") {
				t.Errorf("%s took other tools away", f)
			}
		}
	}
}
