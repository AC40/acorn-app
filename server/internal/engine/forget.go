package engine

import (
	"context"
	"strings"

	"acorn/internal/domain"
)

func (e *Engine) EndSessions(ctx context.Context, botID string, done func()) {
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
	left := make([]chan struct{}, len(live))
	for i, a := range live {
		left[i] = make(chan struct{})
		a.control(func() {
			a.closeRuntime()
			a.dropStored(a.ctx)
			close(left[i])
		})
	}
	go func() {
		for i, a := range live {
			select {
			case <-left[i]:
			case <-a.done:
				if e.ctx.Err() != nil {
					return
				}
				a.dropStored(e.ctx)
			case <-e.ctx.Done():
				return
			}
		}
		done()
	}()
}

func (a *actor) dropStored(ctx context.Context) {
	if a.isChat() {
		a.e.forgetFresh(ctx, a.BotID)
	}
	if a.rtBrain.Kind == "" || !a.resumes() {
		return
	}
	if err := a.e.Store.DeleteRuntimeSessions(ctx, a.BotID, a.storedAs(a.rtBrain)); err != nil {
		a.e.Log.Error("engine: forget a stored session", "session", a.Session, "err", err)
	}
}

func (e *Engine) forgetFresh(ctx context.Context, botID string) {
	if m := e.freshMark(ctx, botID); m != nil && (len(m.Sessions) > 0 || m.Before != nil) {
		m.Sessions, m.Before = nil, nil
		e.saveState(ctx, freshPrefix+botID, m)
	}
	e.setContext(ctx, botID, nil)
}

func (e *Engine) seen(ctx context.Context, botID string, items []domain.Item) []domain.Item {
	h, err := e.Memory.Hidden(ctx, botID)
	if err != nil {
		e.Log.Error("engine: read what was forgotten", "bot", botID, "err", err)
		return nil
	}
	return h.Items(items)
}

func (e *Engine) itemsSeen(ctx context.Context, botID, threadID string, kinds []domain.ItemKind, beforeSeq int64, limit int) ([]domain.Item, error) {
	items, err := e.Store.ItemsByKind(ctx, threadID, kinds, beforeSeq, limit)
	return e.seen(ctx, botID, items), err
}

func (e *Engine) oneSeen(ctx context.Context, botID string, it domain.Item) string {
	if l := e.seen(ctx, botID, []domain.Item{it}); len(l) == 1 {
		return strings.TrimSpace(domain.Deref(l[0].Text))
	}
	return ""
}
