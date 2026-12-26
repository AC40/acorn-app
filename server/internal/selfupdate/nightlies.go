package selfupdate

import (
	"context"
	"time"
)

// Nightly versions: new things early, with more faults. It is only a name: they
// come when there is something new, not every night. The choice is one for
// the server and all apps that use it, so that no app is newer than its server.

// nightliesKey: "1" when the user wants nightly versions.
const nightliesKey = "update:nightlies"

// dockerNightly changes to the nightly image and stays with it.
const dockerNightly = "echo ACORN_VERSION=nightly >> .env && docker compose pull && docker compose up -d"

func (s *Service) canNightlies() bool { return s.Way().CanNightlies && s.Source.Nightly != "" }

// Nightlies says whether new versions include the nightly ones.
func (s *Service) Nightlies(ctx context.Context) bool {
	v, _ := s.Store.Setting(ctx, nightliesKey)
	return v == "1" && s.canNightlies()
}

// SetNightlies turns nightly versions on or off, and looks for a new version.
// Turned off, a nightly version that is installed stays until the next release.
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
	// What was found with the other choice does not count any more.
	s.mu.Lock()
	s.latest, s.checked = "", time.Time{}
	s.mu.Unlock()
	if err := s.Store.DeleteSetting(ctx, seenKey); err != nil {
		return err
	}
	_ = s.Check(ctx) // without the internet, the next look finds it
	return nil
}
