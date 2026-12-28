package bots

import (
	"context"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

func (s *Service) SetConnectionAccess(ctx context.Context, id string, ch store.AccessChange) (c domain.Connection, err error) {
	err = s.ChangeAccess(ctx, func() error {
		c, err = s.store.SetConnectionAccess(ctx, id, ch)
		return err
	})
	if err == nil {
		s.bus.Publish(events.TypeConnection, c)
	}
	return c, err
}

func (s *Service) SetSecretAccess(ctx context.Context, id string, ch store.AccessChange) (x domain.Secret, err error) {
	err = s.ChangeAccess(ctx, func() error {
		x, err = s.store.SetSecretAccess(ctx, id, ch)
		return err
	})
	return x, err
}

func (s *Service) SetBotAccess(ctx context.Context, botID string, connections, secrets []string) error {
	return s.ChangeAccess(ctx, func() error {
		changed, err := s.store.SetBotAccess(ctx, botID, connections, secrets)
		for _, c := range changed {
			s.bus.Publish(events.TypeConnection, c)
		}
		return err
	})
}
