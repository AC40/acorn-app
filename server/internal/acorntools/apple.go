package acorntools

import (
	"context"

	"acorn/internal/tools"
)

// TurnOf names the turn a call belongs to, also for the bot's session in a
// group. Tools of other packages use it for their approval cards.
func (p *Provider) TurnOf(ctx context.Context, call tools.Call) string {
	if call.TurnID != "" || p.Messenger == nil {
		return call.TurnID
	}
	return p.Messenger.CurrentTurn(p.sessionKey(ctx, call))
}
