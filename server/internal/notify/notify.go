// Package notify creates inbox notifications (bots via notify_user, routine
// results), publishes them to clients, and brings back those that the user put
// off for a while.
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

// Service creates notifications.
type Service struct {
	store *store.Store
	bus   events.Publisher
	wake  chan struct{} // the next snooze may end earlier than Run thinks
}

// New returns a service. Run must be started to end snoozes.
func New(s *store.Store, bus events.Publisher) *Service {
	return &Service{store: s, bus: bus, wake: make(chan struct{}, 1)}
}

// Notify stores and publishes a notification.
func (s *Service) Notify(ctx context.Context, botID, title, body string, itemID *string) (domain.Notification, error) {
	n := domain.Notification{ID: domain.NewID(), BotID: botID, Title: domain.Truncate(strings.TrimSpace(title), 200),
		Body: domain.Truncate(strings.TrimSpace(body), 4000), ItemID: itemID, CreatedAt: domain.Now()}
	if err := s.store.CreateNotification(ctx, n); err != nil {
		return n, err
	}
	s.bus.Publish(events.TypeNotification, n)
	return n, nil
}

// Snooze hides a notification until a time, or shows it again (nil).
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

// Run ends snoozes until ctx ends.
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

// endSnoozes ends the snoozes that are over and returns how long to sleep:
// at most a minute, because the computer may have slept, and a full minute
// after an error.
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
