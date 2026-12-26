package appsources

import (
	"context"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
)

type linear struct{ *Service }

func (l linear) check(_ domain.EventConfig, keep *domain.EventConfig) error {
	if keep.AccountID == "" {
		return invalid("connect Linear first")
	}
	return nil
}

func (l linear) fetch(ctx context.Context, c domain.EventConfig, since time.Time) ([]appevents.Event, error) {
	key, err := l.secret(ctx, c.AccountID)
	if err != nil {
		return nil, err
	}
	return l.Client.Linear(ctx, key, since)
}

func (l linear) read(ctx context.Context, _ string, c domain.EventConfig, old *memory, now time.Time) (takeFunc, time.Duration, error) {
	since := now
	if !old.Checked.IsZero() && old.Checked.Before(now) {
		since = old.Checked
	}
	// Some minutes twice: a change can show up late in the API.
	list, err := l.fetch(ctx, c, since.Add(-10*time.Minute))
	return func(m *memory, now time.Time) []appevents.Event { return m.list("").Take(list, now) }, 0, err
}

func (l linear) sample(ctx context.Context, _ string, c domain.EventConfig, now time.Time) ([]appevents.Event, string, error) {
	list, err := l.fetch(ctx, c, now.Add(-14*24*time.Hour))
	return newestFirst(list), "the last 14 days", err
}
