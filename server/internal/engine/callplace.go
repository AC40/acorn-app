package engine

import (
	"context"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// CallPlace is where and when a tool call acts: in the bot's chat, a group, a
// background task, a side chat, or a routine run beside the chat.
type CallPlace struct {
	Session  domain.Session
	Turn     string       // "" when no turn runs
	ThreadID string       // "" = the bot's own chat
	Group    domain.Group // the zero value when it is not a group
}

// PlaceOfCall reads where a call comes from. A call that names a group, a task
// or a side chat that is not the bot's own acts in the bot's chat.
func (e *Engine) PlaceOfCall(ctx context.Context, call tools.Call) CallPlace {
	at := CallPlace{Session: domain.ChatSession(call.BotID), Turn: call.TurnID}
	switch call.Kind {
	case domain.SessionRoutine, domain.SessionFront: // they write into the chat
		at.Session = call.Session
	case domain.SessionGroup:
		if g, err := e.Store.Group(ctx, call.ID); err == nil && slices.Contains(g.MemberIDs, call.BotID) {
			at.Session, at.ThreadID, at.Group = call.Session, g.ThreadID, g
		}
	case domain.SessionTask:
		if t, err := e.Store.Task(ctx, call.ID); err == nil && t.WorkerID == call.BotID {
			at.Session, at.ThreadID = call.Session, t.ThreadID
		}
	case domain.SessionSide:
		if s, err := e.Store.Side(ctx, call.ID); err == nil && s.BotID == call.BotID {
			at.Session, at.ThreadID = call.Session, s.ThreadID
		}
	}
	if at.Turn == "" {
		at.Turn = e.CurrentTurn(at.Session)
	}
	return at
}

// TurnOf names the turn a call belongs to.
func (e *Engine) TurnOf(ctx context.Context, call tools.Call) string {
	return e.PlaceOfCall(ctx, call).Turn
}
