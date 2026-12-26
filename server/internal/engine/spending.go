package engine

import (
	"context"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/usage"
)

// The user's spending limits (package usage). At a limit a bot's turns on an
// API key stop with an error item that offers what helps: a higher limit, or
// the fallback brain, when that is a subscription. The bot's brain works, so
// it is not marked as out: a higher limit counts at once. The safety check
// never stops for a limit; what it costs is counted like everything else.

// Spending knows the limits.
type Spending interface {
	// MaySpend returns a *usage.OverLimit when a paid turn has to stop.
	MaySpend(ctx context.Context, botID string, pending float64) error
	// UsesFallback: the user chose the fallback brain for this month.
	UsesFallback(ctx context.Context, botID string) bool
	// Counted says whether the limits know what a brain costs.
	Counted(b domain.Brain) bool
}

// overLimit is the error that stops work of a bot on brain b, nil when it may
// go on.
func (e *Engine) overLimit(ctx context.Context, botID string, b domain.Brain) error {
	if !e.Spending.Counted(b) {
		return nil
	}
	return e.Spending.MaySpend(ctx, botID, 0)
}

// brainOut says whether a bot's brain cannot work now: it is known not to, or
// the bot is at its limit and the user chose the fallback for that.
func (e *Engine) brainOut(ctx context.Context, bot domain.Bot, b domain.Brain) (brainOut, bool) {
	if o, out := e.outNow(ctx, b); out {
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

// spendingStop describes the limit behind err for the error item, nil when it
// is another error.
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
