package engine

import (
	"context"
	"strings"

	"acorn/internal/domain"
)

// "Forget this" and the engine: a running session has read what is to be
// forgotten, and no brain can unread it. So the bot's sessions end with the
// turn, and the next one starts from the chat as Acorn hands it over, without
// the forgotten words (memory/words.go).

// EndSessions ends the bot's sessions, those that are open as soon as each is
// between two turns, and then calls done once for all.
func (e *Engine) EndSessions(ctx context.Context, botID string, done func()) {
	// The stored sessions first: one that opens from here on starts afresh,
	// also when nothing of the bot has run since the server started.
	if err := e.Store.DeleteRuntimeSessions(ctx, botID, ""); err != nil {
		e.Log.Error("engine: forget the stored sessions", "bot", botID, "err", err)
	}
	e.forgetFresh(ctx, botID)
	e.mu.Lock()
	var live []*actor
	for _, a := range e.actors {
		if a.BotID == botID {
			live = append(live, a)
		}
	}
	e.mu.Unlock()
	left := make(chan struct{}, len(live))
	for _, a := range live {
		a.control(func() {
			a.closeRuntime()
			a.dropStored()
			left <- struct{}{}
		})
	}
	go func() {
		for range live {
			select {
			case <-left:
			case <-e.ctx.Done():
				return
			}
		}
		done()
	}()
}

// dropStored removes what a session stored while EndSessions waited for the
// end of its turn. a.rtBrain is the brain it was opened with last.
func (a *actor) dropStored() {
	if a.isChat() {
		a.e.forgetFresh(a.ctx, a.BotID)
	}
	if a.rtBrain.Kind == "" || !a.resumes() {
		return // it never opened, or is not stored
	}
	if err := a.e.Store.DeleteRuntimeSessions(a.ctx, a.BotID, a.storedAs(a.rtBrain)); err != nil {
		a.e.Log.Error("engine: forget a stored session", "session", a.Session, "err", err)
	}
}

// forgetFresh removes the sessions of a chat that an undo of a fresh start
// would bring back, and the size of the one that ends.
func (e *Engine) forgetFresh(ctx context.Context, botID string) {
	if m := e.freshMark(ctx, botID); m != nil && (len(m.Sessions) > 0 || m.Before != nil) {
		m.Sessions, m.Before = nil, nil
		e.saveState(ctx, freshPrefix+botID, m)
	}
	e.setContext(ctx, botID, nil)
}

// seen returns items as the bot may see them. When Acorn cannot tell what
// was forgotten, it shows none.
func (e *Engine) seen(ctx context.Context, botID string, items []domain.Item) []domain.Item {
	h, err := e.Memory.Hidden(ctx, botID)
	if err != nil {
		e.Log.Error("engine: read what was forgotten", "bot", botID, "err", err)
		return nil
	}
	return h.Items(items)
}

// itemsSeen is ItemsByKind for a text that the bot reads.
func (e *Engine) itemsSeen(ctx context.Context, botID, threadID string, kinds []domain.ItemKind, beforeSeq int64, limit int) ([]domain.Item, error) {
	items, err := e.Store.ItemsByKind(ctx, threadID, kinds, beforeSeq, limit)
	return e.seen(ctx, botID, items), err
}

// oneSeen is itemsSeen for one item ("" text when it is hidden).
func (e *Engine) oneSeen(ctx context.Context, botID string, it domain.Item) string {
	if l := e.seen(ctx, botID, []domain.Item{it}); len(l) == 1 {
		return strings.TrimSpace(domain.Deref(l[0].Text))
	}
	return ""
}
