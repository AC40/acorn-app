package acorntools

import (
	"context"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/tools"
)

// callBot returns the calling bot with the thread of the place it acts in.
func (p *Provider) callBot(ctx context.Context, call tools.Call) (domain.Bot, engine.CallPlace, error) {
	bot, err := p.Store.Bot(ctx, call.BotID)
	at := p.Engine.PlaceOfCall(ctx, call)
	if at.ThreadID != "" {
		bot.ThreadID = at.ThreadID
	}
	return bot, at, err
}

// inRoutineRun says whether a routine, and not the user, is the reason that
// the bot works.
func (p *Provider) inRoutineRun(ctx context.Context, call tools.Call) bool {
	return p.Engine.CurrentTrigger(p.Engine.PlaceOfCall(ctx, call).Session) == domain.TurnByRoutine
}
