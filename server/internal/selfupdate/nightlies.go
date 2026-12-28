package selfupdate

import (
	"context"
	"time"
)

const nightliesKey = "update:nightlies"

const dockerNightly = "echo ACORN_VERSION=nightly >> .env && docker compose pull && docker compose up -d"

func (s *Service) canNightlies() bool { return s.Way().CanNightlies && s.Source.Nightly != "" }

func (s *Service) Nightlies(ctx context.Context) bool {
	v, _ := s.Store.Setting(ctx, nightliesKey)
	return v == "1" && s.canNightlies()
}

func (s *Service) SetNightlies(ctx context.Context, on bool) error {
	if on && !s.canNightlies() {
		return problem("not_possible", "This server has no nightly versions.", s.Way().Hint)
	}
	if on == s.Nightlies(ctx) {
		return nil
	}
	v := "0"
	if on {
		v = "1"
	}
	if err := s.Store.SetSetting(ctx, nightliesKey, v); err != nil {
		return err
	}
	s.mu.Lock()
	s.latest, s.checked = "", time.Time{}
	s.mu.Unlock()
	if err := s.Store.DeleteSetting(ctx, seenKey); err != nil {
		return err
	}
	_ = s.Check(ctx)
	return nil
}
