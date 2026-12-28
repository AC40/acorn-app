package usage

import (
	"context"
	"strings"
	"time"
)

const usedUp = 99.5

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
	name, _, _ = strings.Cut(name, "_")
	return strings.Contains(strings.ToLower(model), name)
}
