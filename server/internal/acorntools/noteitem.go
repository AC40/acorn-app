package acorntools

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// noteItem finds the message an inbox note belongs to, so that a click on
// the note opens the thread there: the notify_user call of the running turn,
// else the last thing the bot wrote in it, else the message it works on.
// It is nil when no turn runs.
func (p *Provider) noteItem(ctx context.Context, call tools.Call) *string {
	if call.TaskID != "" {
		// The work is in the task's own thread: its card in the chat leads there.
		if t, err := p.Store.Task(ctx, call.TaskID); err == nil {
			return domain.StrPtr(t.CardItemID)
		}
		return nil
	}
	key, turn := p.sessionKey(ctx, call), call.TurnID
	if turn == "" && p.Messenger != nil {
		turn = p.Messenger.CurrentTurn(key)
	}
	if turn == "" {
		return nil
	}
	var threadID string
	if g, ok := p.callGroup(ctx, call); ok {
		threadID = g.ThreadID
	} else if b, err := p.Store.Bot(ctx, call.BotID); err == nil {
		threadID = b.ThreadID
	}
	items, err := p.Store.TurnItems(ctx, threadID, turn)
	if err != nil {
		return nil
	}
	written := ""
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Author.ID == nil || *it.Author.ID != call.BotID {
			continue
		}
		switch it.Kind {
		case domain.KindToolCall:
			var d domain.ToolCallData
			if json.Unmarshal(it.Data, &d) == nil && strings.Contains(domain.Deref(d.Tool)+" "+d.Title, "notify_user") {
				return &it.ID
			}
		case domain.KindAssistantMessage:
			if written == "" {
				written = it.ID
			}
		}
	}
	if written == "" && p.Messenger != nil {
		written = p.Messenger.CurrentInputItem(key)
	}
	return domain.StrPtr(written)
}
