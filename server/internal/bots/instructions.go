package bots

import (
	"context"
	"strings"

	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// author is who acts in ctx: the bot whose tool runs, else the user on the
// device that sent the request.
func (s *Service) author(ctx context.Context) domain.InstructionAuthor {
	if id := auth.BotFrom(ctx); id != "" {
		a := domain.InstructionAuthor{Kind: domain.AuthorBot, ID: id}
		if b, err := s.store.Bot(ctx, id); err == nil {
			a.Name = b.Name
		}
		return a
	}
	a := domain.InstructionAuthor{Kind: domain.AuthorUser}
	if id := auth.DeviceFrom(ctx); id != "" {
		if d, err := s.store.Device(ctx, id); err == nil {
			a.ID, a.Name = id, d.Name
		}
	}
	return a
}

// InstructionHistory lists the versions of a bot's instructions, newest
// (the current one) first.
func (s *Service) InstructionHistory(ctx context.Context, id string) ([]domain.InstructionVersion, error) {
	b, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return nil, err
	}
	return s.store.InstructionVersions(ctx, b.ID)
}

// RestoreInstructions makes an earlier version the current one again. That
// is a new version, so nothing is lost.
func (s *Service) RestoreInstructions(ctx context.Context, id string, version int) (domain.Bot, error) {
	s.instrMu.Lock()
	defer s.instrMu.Unlock()
	b, err := s.store.Bot(ctx, strings.TrimPrefix(id, "@"))
	if err != nil {
		return b, err
	}
	vs, err := s.store.InstructionVersions(ctx, b.ID)
	if err != nil {
		return b, err
	}
	for _, v := range vs {
		if v.Version != version {
			continue
		}
		if v.Text == b.Instructions {
			return b, nil
		}
		b.Instructions, b.UpdatedAt = v.Text, domain.Now()
		if err := s.store.UpdateBot(ctx, b); err != nil {
			return b, err
		}
		if err := s.store.AddInstructionVersion(ctx, b.ID, v.Text, s.author(ctx), &version, b.UpdatedAt); err != nil {
			return b, err
		}
		out, err := s.Get(ctx, b.ID)
		if err == nil {
			s.bus.Publish(events.TypeBotUpdated, out)
		}
		return out, err
	}
	return b, store.ErrNotFound
}
