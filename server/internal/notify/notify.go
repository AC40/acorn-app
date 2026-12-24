// Package notify creates inbox notifications (bots via notify_user, routine
// results) and publishes them to clients.
package notify

import (
	"context"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// Service creates notifications.
type Service struct {
	store *store.Store
	bus   events.Publisher
}

// New returns a service.
func New(s *store.Store, bus events.Publisher) *Service { return &Service{store: s, bus: bus} }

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
