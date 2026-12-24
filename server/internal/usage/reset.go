package usage

import (
	"context"
	"strings"
	"time"
)

// usedUp is the share of a window from which on it counts as used up; the
// services round their numbers.
const usedUp = 99.5

// ResetOf is when a used-up plan of one agent works again: the latest reset
// of its full windows. Nil when it is not known, or nothing is used up.
// model names the model that hit the limit: a window for other models only
// (opus, sonnet) does not count.
func (s *LimitsService) ResetOf(ctx context.Context, id, model string) *time.Time {
	for _, src := range s.Sources(ctx) {
		if src.ID != id || src.Read == nil {
			continue
		}
		return resetOf(s.one(ctx, src, true), model)
	}
	return nil
}

func resetOf(l Limits, model string) *time.Time {
	if l.Status != "ok" {
		return nil
	}
	var at *time.Time
	for _, w := range l.Windows {
		if w.UsedPercent < usedUp || w.ResetsAt == nil || !windowCounts(w.ID, model) {
			continue
		}
		if at == nil || w.ResetsAt.After(*at) {
			at = w.ResetsAt
		}
	}
	return at
}

// windowCounts leaves out the windows of other models. When it is not known
// which model ran, a window of one model does not count.
func windowCounts(id, model string) bool {
	name := ""
	switch {
	case id == "seven_day_opus" || id == "seven_day_sonnet":
		name = strings.TrimPrefix(id, "seven_day_")
	case strings.HasPrefix(id, "model_"):
		name = strings.TrimPrefix(id, "model_")
	default:
		return true
	}
	name, _, _ = strings.Cut(name, "_") // "opus_4" -> "opus"
	return strings.Contains(strings.ToLower(model), name)
}
