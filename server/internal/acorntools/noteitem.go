package acorntools

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

func (p *Provider) noteItem(ctx context.Context, call tools.Call) *string {
	if call.TaskID() != "" {
		if t, err := p.Store.Task(ctx, call.TaskID()); err == nil {
			return domain.StrPtr(t.CardItemID)
		}
		return nil
	}
	bot, at, err := p.callBot(ctx, call)
	if err != nil || at.Turn == "" {
		return nil
	}
	items, err := p.Store.TurnItems(ctx, bot.ThreadID, at.Turn)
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
	if written == "" {
		written = p.Engine.CurrentInputItem(at.Session)
	}
	return domain.StrPtr(written)
}
