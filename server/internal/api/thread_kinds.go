package api

import (
	"context"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

// thread is what the user can do in a thread. A bot's own chat, a group, a
// background task and a side question each do it their own way.
type thread interface {
	id() string
	// title is the name the user knows the thread by.
	title(ctx context.Context) (string, error)
	// send gives the message to who answers here. deliver says what happens
	// when a bot is busy; only a bot's own chat has that choice.
	send(ctx context.Context, m engine.MessageInput, deliver string) (domain.Item, error)
	cancel(ctx context.Context) (bool, error)
	removeQueued(ctx context.Context, itemID string) error
	// queueOwner is the bot whose waiting messages can be changed and moved.
	queueOwner() (domain.Bot, error)
	// answerer is the bot that answers here, or nil when nobody does.
	answerer(ctx context.Context) (*domain.Bot, error)
	// changed tells the apps about a new unread count.
	changed(ctx context.Context)
}

func (s *Server) threadByID(ctx context.Context, id string) (thread, error) {
	b, err := s.Store.BotByThread(ctx, id)
	if !errors.Is(err, store.ErrNotFound) {
		return botThread{s, b}, err
	}
	t, err := s.Store.TaskByThread(ctx, id)
	if !errors.Is(err, store.ErrNotFound) {
		return taskThread{s, t}, err
	}
	sd, err := s.Store.SideByThread(ctx, id)
	if !errors.Is(err, store.ErrNotFound) {
		return sideThread{s, sd.SideChat}, err
	}
	g, err := s.Store.GroupByThread(ctx, id)
	return groupThread{s, g}, toNotFound(err, "thread")
}

// --- a bot's own chat ---

type botThread struct {
	s   *Server
	bot domain.Bot
}

func (t botThread) id() string { return t.bot.ThreadID }

func (t botThread) title(context.Context) (string, error) { return t.bot.Name, nil }

func (t botThread) send(ctx context.Context, m engine.MessageInput, deliver string) (domain.Item, error) {
	e := t.s.Engine
	m.Hold = deliver == "steer" || deliver == "now"
	it, err := e.SendUserMessage(ctx, t.bot.ID, m)
	if err != nil || e.CurrentTurn(domain.ChatSession(t.bot.ID)) == "" {
		return it, err
	}
	// The message is in the queue by now. Whatever goes wrong from here
	// leaves it there, so the send itself still worked.
	switch deliver {
	case "steer":
		st, outcome, err := e.SteerQueued(ctx, domain.ChatSession(t.bot.ID), it.ID)
		if err == nil {
			it = st
		}
		if outcome != engine.SteerSteered {
			e.ReleaseMessage(t.bot.ID, it.ID)
		}
	case "now":
		_, _ = e.SendQueuedNow(ctx, domain.ChatSession(t.bot.ID), it.ID)
	}
	return it, nil
}

func (t botThread) cancel(ctx context.Context) (bool, error) {
	return t.s.Engine.Cancel(ctx, t.bot.ID), nil
}

func (t botThread) removeQueued(ctx context.Context, itemID string) error {
	return t.s.Engine.RemoveQueued(ctx, domain.ChatSession(t.bot.ID), itemID)
}

func (t botThread) queueOwner() (domain.Bot, error) { return t.bot, nil }

func (t botThread) answerer(context.Context) (*domain.Bot, error) { return &t.bot, nil }

func (t botThread) changed(ctx context.Context) {
	if b, err := t.s.Bots.Get(ctx, t.bot.ID); err == nil {
		t.s.Bus.Publish(events.TypeBotUpdated, b)
	}
}

// --- a group ---

type groupThread struct {
	s     *Server
	group domain.Group
}

func (t groupThread) id() string { return t.group.ThreadID }

func (t groupThread) title(context.Context) (string, error) { return t.group.Name, nil }

func (t groupThread) send(ctx context.Context, m engine.MessageInput, _ string) (domain.Item, error) {
	return t.s.Engine.SendGroupMessage(ctx, t.group.ID, m)
}

func (t groupThread) cancel(ctx context.Context) (bool, error) {
	return t.s.Engine.CancelGroup(ctx, t.group.ID), nil
}

func (t groupThread) removeQueued(ctx context.Context, itemID string) error {
	return t.s.Engine.RemoveQueuedGroup(ctx, t.group.ID, itemID)
}

func (t groupThread) queueOwner() (domain.Bot, error) {
	return domain.Bot{}, httpx.Err(409, "group_queue", "Waiting messages in a group can only be removed.",
		"Remove the message and send it again.")
}

func (t groupThread) answerer(ctx context.Context) (*domain.Bot, error) {
	if len(t.group.MemberIDs) == 0 {
		return nil, nil
	}
	lead, err := t.s.Store.Bot(ctx, t.group.MemberIDs[0])
	return &lead, err
}

func (t groupThread) changed(ctx context.Context) {
	if g, err := t.s.Groups.Get(ctx, t.group.ID); err == nil {
		t.s.Bus.Publish(events.TypeGroupUpdated, g)
	}
}

// --- a background task ---

type taskThread struct {
	s    *Server
	task domain.Task
}

func (t taskThread) id() string { return t.task.ThreadID }

func (t taskThread) title(context.Context) (string, error) { return t.task.Title, nil }

func (t taskThread) send(ctx context.Context, m engine.MessageInput, _ string) (domain.Item, error) {
	return t.s.Engine.MessageTask(ctx, "", t.task.ID, m)
}

func (t taskThread) cancel(ctx context.Context) (bool, error) {
	if t.task.Ended() {
		return false, nil
	}
	_, err := t.s.Engine.StopTask(ctx, t.task.ID, "user")
	return err == nil, err
}

func (t taskThread) removeQueued(context.Context, string) error { return engine.ErrNotQueued }

func (t taskThread) queueOwner() (domain.Bot, error) {
	return domain.Bot{}, httpx.Err(409, "task_queue", "A background task reads messages at once; there is no queue to change.", "")
}

func (t taskThread) answerer(context.Context) (*domain.Bot, error) { return nil, nil }

func (t taskThread) changed(context.Context) {} // a task has no unread count

// --- a side question ---

type sideThread struct {
	s    *Server
	side domain.SideChat
}

func (t sideThread) id() string { return t.side.ThreadID }

func (t sideThread) title(ctx context.Context) (string, error) {
	b, err := t.s.Store.Bot(ctx, t.side.BotID)
	return b.Name, err
}

func (t sideThread) send(ctx context.Context, m engine.MessageInput, _ string) (domain.Item, error) {
	return t.s.Engine.MessageSide(ctx, t.side.ID, m)
}

func (t sideThread) cancel(context.Context) (bool, error) {
	return t.s.Engine.CancelSide(t.side.BotID, t.side.ID), nil
}

func (t sideThread) removeQueued(ctx context.Context, itemID string) error {
	return t.s.Engine.RemoveQueued(ctx, domain.SideSession(t.side.BotID, t.side.ID), itemID)
}

func (t sideThread) queueOwner() (domain.Bot, error) {
	return domain.Bot{}, httpx.Err(409, "side_queue", "Waiting messages in a side question can only be removed.", "")
}

func (t sideThread) answerer(context.Context) (*domain.Bot, error) { return nil, nil }

func (t sideThread) changed(context.Context) {} // a side question has no unread count
