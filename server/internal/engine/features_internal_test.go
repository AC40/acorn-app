package engine

import (
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/features"
)

// A bot must not read about a tool it does not have.
func TestGuidesWithoutTurnedOffFeatures(t *testing.T) {
	t.Parallel()
	text := func(off ...string) string { return workGuide("/bin", off) + toolGuide(domain.BotPermissions{}, off) }
	for f, words := range map[string][]string{
		features.Routines: {"routine_", "event_sources", "a routine can"},
		features.Tasks:    {"task_start", "background task"},
		features.Pages:    {"page_", "data_create"},
	} {
		for _, w := range words {
			if !strings.Contains(text(), w) {
				t.Errorf("the guide does not have %q any more: put %s right in guideParts", w, f)
			}
			if strings.Contains(strings.ToLower(text(f)), w) {
				t.Errorf("%s is off, but the guide says %q", f, w)
			}
		}
		if got := text(f); !strings.Contains(got, "\n- Memory: ") || !strings.Contains(got, "\n- Secrets: ") || strings.Contains(got, "\n\n\n") {
			t.Errorf("%s: other lines are damaged", f)
		}
	}
	if strings.Contains(callHeader("", "", false), "task_start") || !strings.Contains(callHeader("", "", true), "task_start") {
		t.Error("call header")
	}
}
