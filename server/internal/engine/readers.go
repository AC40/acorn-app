package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// Readers lists the bots that see what the calling session writes, the
// caller first: the members of a group, the owner of a task and whoever asked
// for it, the bot whose message is being answered. Tools with data that only
// some bots may see (mail accounts) must stay inside this circle.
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
	if call.GroupID != "" {
		if err := group(call.GroupID); err != nil {
			return nil, err
		}
	}
	if call.TaskID != "" {
		t, err := e.Store.Task(ctx, call.TaskID)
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
			add(e.behind(ctx, t.Origin.InputItemID)...)
		}
	}
	ctx = tools.WithSide(tools.WithRoutine(ctx, call.RoutineID), call.SideID)
	if a := e.existingActor(CallerKey(ctx, call.BotID, call.GroupID, call.TaskID)); a != nil {
		if in := a.currentInput(); in != nil && in.fromBotID != "" {
			add(e.behind(ctx, in.itemID)...)
		}
	}
	return out, nil
}

// behind lists the bots that wait for what comes of a message of another bot.
func (e *Engine) behind(ctx context.Context, itemID string) []string {
	it, err := e.Store.Item(ctx, itemID)
	if err != nil || it.Kind != domain.KindBotMessage {
		return nil
	}
	var d domain.BotMessageData
	_ = json.Unmarshal(it.Data, &d)
	if d.ReplyToItemID == nil {
		return append([]string{d.FromBotID}, d.Behind...)
	}
	// An answer to a question of this bot: the bot that answered waits for
	// nothing, but the question may have been asked for others.
	q, err := e.Store.Item(ctx, *d.ReplyToItemID)
	if err != nil || q.Kind != domain.KindBotMessage {
		return []string{d.FromBotID} // not known: the careful side
	}
	var asked domain.BotMessageData
	_ = json.Unmarshal(q.Data, &asked)
	return asked.Behind
}

// readersBehind lists who reads along in the session that sends a message,
// without the sender. When that cannot be found out, the message must not go:
// the receiver would take the conversation for a private one.
func (e *Engine) readersBehind(ctx context.Context, fromBotID string) ([]string, error) {
	call, ok := tools.CallOf(ctx)
	if !ok || call.BotID != fromBotID {
		call = tools.Call{BotID: fromBotID, RoutineID: tools.RoutineOf(ctx), SideID: tools.SideOf(ctx)}
	}
	ids, err := e.Readers(ctx, call)
	if err != nil {
		return nil, fmt.Errorf("the message was not sent, because it could not be checked who reads along: %w", err)
	}
	return ids[1:], nil
}
