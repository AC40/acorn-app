package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

func (e *Engine) Readers(ctx context.Context, call tools.Call) ([]string, error) {
	out := []string{call.BotID}
	add := func(ids ...string) {
		for _, id := range ids {
			if id != "" && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	group := func(id string) error {
		g, err := e.Store.Group(ctx, id)
		if err != nil {
			return err
		}
		add(g.MemberIDs...)
		return nil
	}
	if call.GroupID() != "" {
		if err := group(call.GroupID()); err != nil {
			return nil, err
		}
	}
	if call.TaskID() != "" {
		t, err := e.Store.Task(ctx, call.TaskID())
		if err != nil {
			return nil, err
		}
		add(t.OwnerID, t.WorkerID, t.Origin.FromBotID)
		if id := domain.Deref(t.GroupID); id != "" {
			if err := group(id); err != nil {
				return nil, err
			}
		}
		if t.Origin.InputItemID != "" {
			ids, err := e.behind(ctx, t.Origin.InputItemID)
			if err != nil {
				return nil, err
			}
			add(ids...)
		}
	}
	if a := e.existingActor(call.Session); a != nil {
		if in := a.currentInput(); in != nil && in.fromBotID != "" {
			ids, err := e.behind(ctx, in.itemID)
			if err != nil {
				return nil, err
			}
			add(ids...)
		}
	}
	return out, nil
}

func (e *Engine) behind(ctx context.Context, itemID string) ([]string, error) {
	it, err := e.Store.Item(ctx, itemID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil || it.Kind != domain.KindBotMessage {
		return nil, err
	}
	var d domain.BotMessageData
	if err := json.Unmarshal(it.Data, &d); err != nil {
		return nil, err
	}
	if d.ReplyToItemID == nil {
		return append([]string{d.FromBotID}, d.Behind...), nil
	}
	q, err := e.Store.Item(ctx, *d.ReplyToItemID)
	if errors.Is(err, store.ErrNotFound) || err == nil && q.Kind != domain.KindBotMessage {
		return []string{d.FromBotID}, nil
	}
	if err != nil {
		return nil, err
	}
	var asked domain.BotMessageData
	if err := json.Unmarshal(q.Data, &asked); err != nil {
		return nil, err
	}
	return asked.Behind, nil
}

func (e *Engine) readersBehind(ctx context.Context, fromBotID string) ([]string, error) {
	call := tools.CallOf(ctx)
	if call.BotID != fromBotID {
		call = tools.Call{Session: domain.ChatSession(fromBotID)}
	}
	ids, err := e.Readers(ctx, call)
	if err != nil {
		return nil, fmt.Errorf("the message was not sent, because it could not be checked who reads along: %w", err)
	}
	return ids[1:], nil
}
