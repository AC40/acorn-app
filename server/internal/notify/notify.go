package notify

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

type Service struct {
	store *store.Store
	bus   events.Publisher
	wake  chan struct{}
}

func New(s *store.Store, bus events.Publisher) *Service {
	return &Service{store: s, bus: bus, wake: make(chan struct{}, 1)}
}

func (s *Service) Notify(ctx context.Context, botID, title, body string, itemID *string) (domain.Notification, error) {
	n := domain.Notification{ID: domain.NewID(), BotID: botID, Title: domain.Truncate(strings.TrimSpace(title), 200),
		Body: domain.Truncate(strings.TrimSpace(body), 4000), ItemID: itemID, CreatedAt: domain.Now()}
	if err := s.store.CreateNotification(ctx, n); err != nil {
		return n, err
	}
	s.bus.Publish(events.TypeNotification, n)
	return n, nil
}

func (s *Service) Snooze(ctx context.Context, id string, until *time.Time) (domain.Notification, error) {
	if err := s.store.SnoozeNotification(ctx, id, until); err != nil {
		return domain.Notification{}, err
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	n, err := s.store.Notification(ctx, id)
	if err == nil {
		s.bus.Publish(events.TypeNotificationUpdated, n)
	}
	return n, err
}

func (s *Service) Run(ctx context.Context, log *slog.Logger) {
	for {
		wait, err := s.endSnoozes(ctx)
		if err != nil && ctx.Err() == nil {
			log.Error("notify: end snoozes", "err", err)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

func (s *Service) endSnoozes(ctx context.Context) (time.Duration, error) {
	now := domain.Now()
	back, err := s.store.WakeNotifications(ctx, now)
	if err != nil {
		return time.Minute, err
	}
	for _, n := range back {
		s.bus.Publish(events.TypeNotificationUpdated, n)
	}
	at, err := s.store.NextNotificationWake(ctx)
	if err != nil || at == nil {
		return time.Minute, err
	}
	return min(time.Minute, max(at.Sub(now), 10*time.Millisecond)), nil
}
