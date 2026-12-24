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

// EndSessions ends the bot's sessions as soon as each is between two turns,
// and then calls done once for all.
func (e *Engine) EndSessions(ctx context.Context, botID string, done func()) {
	e.mu.Lock()
	var live []*actor
	for _, a := range e.actors {
		if a.botID == botID {
			live = append(live, a)
		}
	}
	e.mu.Unlock()
	left := make(chan struct{}, len(live))
	for _, a := range live {
		a.control(func() {
			a.closeRuntime()
			if a.beside == "" && a.side == "" {
				a.dropStored()
			}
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

// dropStored removes the stored sessions of an actor, also those that an
// undo of a fresh start would bring back.
func (a *actor) dropStored() {
	e, ctx := a.e, a.ctx
	suffix := groupSuffix(a.groupID) + taskSuffix(a.taskID)
	if suffix != "" {
		if bot, err := e.Store.Bot(ctx, a.botID); err == nil {
			_ = e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(bot.Brain)+suffix)
		}
		return
	}
	if l, err := e.Store.ChatSessions(ctx, a.botID); err == nil {
		for _, s := range l {
			_ = e.Store.DeleteRuntimeSessions(ctx, a.botID, s.Harness)
		}
	}
	if m := e.freshMark(ctx, a.botID); m != nil && (len(m.Sessions) > 0 || m.Before != nil) {
		m.Sessions, m.Before = nil, nil
		_ = e.Store.SetSetting(ctx, freshPrefix+a.botID, string(domain.MustJSON(m)))
	}
	e.setContext(ctx, a.botID, nil)
}

// seen returns items as the bot may see them. When Acorn cannot tell what
// was forgotten, it shows none.
func (e *Engine) seen(ctx context.Context, botID string, items []domain.Item) []domain.Item {
	if e.Memory == nil {
		return items
	}
	h, err := e.Memory.Hidden(ctx, botID)
	if err != nil {
		e.Log.Error("engine: read what was forgotten", "bot", botID, "err", err)
		return nil
	}
	return h.Items(items)
}

// itemsSeen is ItemsByKind for a text that the bot reads.
func (e *Engine) itemsSeen(ctx context.Context, botID, threadID string, kinds []string, beforeSeq int64, limit int) ([]domain.Item, error) {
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
