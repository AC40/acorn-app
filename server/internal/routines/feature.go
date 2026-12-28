package routines

import (
	"context"

	"acorn/internal/domain"
	"acorn/internal/features"
)

func (s *Service) featureOff(ctx context.Context, r domain.Routine) bool {
	return r.CreatedBy != domain.CreatedByChief && !features.On(ctx, s.store, features.Routines)
}

func (s *Service) FeatureOn(ctx context.Context) error {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	defer s.poke()
	list, err := s.store.Routines(ctx, "")
	if err != nil {
		return err
	}
	now := s.now()
	for _, r := range list {
		if !r.Enabled || r.CreatedBy == domain.CreatedByChief {
			continue
		}
		if err := s.settleLocked(ctx, r, now, rest{watchesToo: true}); err != nil {
			return err
		}
		s.publish(ctx, r.ID)
	}
	return nil
}
