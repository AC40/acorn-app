package engine

import (
	"context"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// place is what a thread belongs to: exactly one of the fields is set.
type place struct {
	bot   *domain.Bot // its chat
	group *domain.Group
	side  *store.SideRecord
	task  *domain.Task
}

// placeOf finds the place of a thread. store.ErrNotFound: it is gone (a
// closed side chat, a deleted group or bot).
func (e *Engine) placeOf(ctx context.Context, threadID string) (place, error) {
	b, err := e.Store.BotByThread(ctx, threadID)
	if err == nil {
		return place{bot: &b}, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return place{}, err
	}
	g, err := e.Store.GroupByThread(ctx, threadID)
	if err == nil {
		return place{group: &g}, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return place{}, err
	}
	s, err := e.Store.SideByThread(ctx, threadID)
	if err == nil {
		return place{side: &s}, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return place{}, err
	}
	t, err := e.Store.TaskByThread(ctx, threadID)
	if err != nil {
		return place{}, err
	}
	return place{task: &t}, nil
}

// session is the session that a bot has in the place.
func (p place) session(botID string) domain.Session {
	switch {
	case p.group != nil:
		return domain.GroupSession(botID, p.group.ID)
	case p.side != nil:
		return domain.SideSession(p.side.BotID, p.side.ID)
	case p.task != nil:
		return domain.TaskSession(p.task.WorkerID, p.task.ID)
	}
	return domain.ChatSession(botID)
}
