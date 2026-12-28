package acorntools

import (
	"context"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/tools"
)

func (p *Provider) callBot(ctx context.Context, call tools.Call) (domain.Bot, engine.CallPlace, error) {
	bot, err := p.Store.Bot(ctx, call.BotID)
	at := p.Engine.PlaceOfCall(ctx, call)
	if at.ThreadID != "" {
		bot.ThreadID = at.ThreadID
	}
	return bot, at, err
}

func (p *Provider) inRoutineRun(ctx context.Context, call tools.Call) bool {
	return p.Engine.CurrentTrigger(p.Engine.PlaceOfCall(ctx, call).Session) == domain.TurnByRoutine
}
