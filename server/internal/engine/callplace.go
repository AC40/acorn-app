package engine

import (
	"context"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type CallPlace struct {
	Session  domain.Session
	Turn     string
	ThreadID string
	Group    domain.Group
}

func (e *Engine) PlaceOfCall(ctx context.Context, call tools.Call) CallPlace {
	at := CallPlace{Session: domain.ChatSession(call.BotID), Turn: call.TurnID}
	switch call.Kind {
	case domain.SessionRoutine, domain.SessionFront:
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

func (e *Engine) TurnOf(ctx context.Context, call tools.Call) string {
	return e.PlaceOfCall(ctx, call).Turn
}
