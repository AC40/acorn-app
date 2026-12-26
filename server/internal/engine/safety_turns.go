package engine

import (
	"context"
	"encoding/json"
	"time"

	"acorn/internal/approvals/evidence"
	"acorn/internal/domain"
)

// What the safety check (safety.go) needs to know about work that goes on
// later, side questions and fallback brains.

// markLife is how old a step must be that markAgain judges by itself: the
// marks of a task are removed some time after it (store.PruneSafety), and
// those of a routine when it runs again.
const markLife = 24 * time.Hour

// markAgain marks a session that takes up earlier work: the prompt tells it
// what that work did and what its tools returned. The work can have run in
// another session of the bot, and a limit of a week outlives the marks.
func (a *actor) markAgain(ctx context.Context, bot domain.Bot, turns []string, mark func(kind, label string, senders ...string)) {
	e := a.e
	marks, err := e.Store.OutsideMarksOfTurns(ctx, bot.ID, turns)
	if err != nil {
		mark("web", "Earlier work") // the safe side
		return
	}
	for _, m := range marks {
		mark(m.Kind, m.Label, m.Senders...)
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
				// Whether it was text of others is no longer known.
				mark("tool", "What “"+domain.Truncate(oneLine(d.Title), 60)+"” returned")
			}
		}
	}
}

// markSideQuestion passes on what the chat has read: a side question starts
// with the chat's words.
func (a *actor) markSideQuestion(ctx context.Context, bot domain.Bot) {
	a.e.Approvals.PassMarks(ctx, domain.ChatSession(bot.ID), a.Session, bot.ID)
}

// sideMarksToChat does the same the other way, when a side talk moves into
// the chat.
func (e *Engine) sideMarksToChat(ctx context.Context, botID, sideID string) {
	e.Approvals.PassMarks(ctx, domain.SideSession(botID, sideID), domain.ChatSession(botID), botID)
}

// workingBrain is the brain a bot can use now: its fallback while its own is
// out. The check must not ask a brain that cannot answer.
func (e *Engine) workingBrain(ctx context.Context, bot domain.Bot) domain.Brain {
	if o, out := e.brainOut(ctx, bot, bot.Brain); out {
		if fb, ok, _ := e.usableFallback(ctx, bot, bot.Brain, o.Cause); ok {
			return fb
		}
	}
	return bot.Brain
}
