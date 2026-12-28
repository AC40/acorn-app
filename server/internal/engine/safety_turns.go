package engine

import (
	"context"
	"encoding/json"
	"time"

	"acorn/internal/approvals/evidence"
	"acorn/internal/domain"
)

const markLife = 24 * time.Hour

func (a *actor) markAgain(ctx context.Context, bot domain.Bot, turns []string, mark func(kind, label string, senders ...string)) {
	e := a.e
	marks, err := e.Store.OutsideMarksOfTurns(ctx, bot.ID, turns)
	if err != nil {
		mark("web", "Earlier work")
		return
	}
	for _, m := range marks {
		mark(m.Kind, m.UntrustedLabel, m.Senders...)
	}
	for _, turn := range turns {
		items, err := e.Store.TurnItems(ctx, bot.ThreadID, turn)
		if err != nil {
			mark("web", "Earlier work")
			continue
		}
		for _, it := range items {
			if it.Kind != domain.KindToolCall || e.cfg.Now().Sub(it.CreatedAt) < markLife {
				continue
			}
			var d domain.ToolCallData
			_ = json.Unmarshal(it.Data, &d)
			for _, src := range evidence.SourcesOf(d) {
				mark(src.Kind, src.Label)
			}
			if domain.Deref(d.Server) != "" && domain.Deref(d.Output) != "" {
				mark("tool", "What “"+domain.Truncate(oneLine(d.Title), 60)+"” returned")
			}
		}
	}
}

func (a *actor) markSideQuestion(ctx context.Context, bot domain.Bot) {
	a.e.Approvals.PassMarks(ctx, domain.ChatSession(bot.ID), a.Session, bot.ID)
}

func (e *Engine) sideMarksToChat(ctx context.Context, botID, sideID string) {
	e.Approvals.PassMarks(ctx, domain.SideSession(botID, sideID), domain.ChatSession(botID), botID)
}

func (e *Engine) workingBrain(ctx context.Context, bot domain.Bot) domain.Brain {
	if o, out := e.brainOut(ctx, bot, bot.Brain); out {
		if fb, ok, _ := e.usableFallback(ctx, bot, bot.Brain, o.Cause); ok {
			return fb
		}
	}
	return bot.Brain
}
