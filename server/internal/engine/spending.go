package engine

import (
	"context"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/usage"
)

type Spending interface {
	MaySpend(ctx context.Context, botID string, pending float64) error
	UsesFallback(ctx context.Context, botID string) bool
	Counted(b domain.Brain) bool
}

func (e *Engine) overLimit(ctx context.Context, botID string, b domain.Brain) error {
	if !e.Spending.Counted(b) {
		return nil
	}
	return e.Spending.MaySpend(ctx, botID, 0)
}

func (e *Engine) brainOut(ctx context.Context, bot domain.Bot, b domain.Brain) (brainOut, bool) {
	if o, out := e.outNow(ctx, bot.ID, b); out {
		return o, true
	}
	if !e.Spending.UsesFallback(ctx, bot.ID) {
		return brainOut{}, false
	}
	return spendingOut(e.overLimit(ctx, bot.ID, b))
}

func spendingOut(err error) (brainOut, bool) {
	var over *usage.OverLimit
	if !errors.As(err, &over) {
		return brainOut{}, false
	}
	return brainOut{Cause: domain.CauseSpending, Until: over.ResetsAt, Known: true}, true
}

func (e *Engine) spendingStop(ctx context.Context, bot domain.Bot, err error) *domain.SpendingStop {
	var over *usage.OverLimit
	if !errors.As(err, &over) {
		return nil
	}
	s := &domain.SpendingStop{LimitUSD: over.LimitUSD, SpentUSD: over.SpentUSD, ForAll: over.ForAll, ResetsAt: over.ResetsAt}
	if fb, ok, _ := e.usableFallback(ctx, bot, bot.Brain, domain.CauseSpending); ok {
		s.Fallback = &fb
	}
	return s
}
