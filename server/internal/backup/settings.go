package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Schedules.
const (
	EveryOff  = "off"
	EveryDay  = "daily"
	EveryWeek = "weekly"
)

// Settings are the user's choices.
type Settings struct {
	Every string `json:"every"`
	// Time is the clock time in the user's time zone, "03:30".
	Time string `json:"time"`
	// Weekday is 0 (Sunday) to 6 for weekly backups.
	Weekday int `json:"weekday"`
	// Keep is how many automatic backups stay.
	Keep int `json:"keep"`
	// MaxBytes is what all backups together may take.
	MaxBytes int64 `json:"maxBytes"`
}

// DefaultSettings are used until the user chose something. Automatic
// backups are off: they hold secrets and take room, so the user decides.
func DefaultSettings() Settings {
	return Settings{Every: EveryOff, Time: "03:30", Weekday: 0, Keep: 7, MaxBytes: 10 * gb}
}

var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (s Settings) check() error {
	bad := func(m string) error { return &Problem{"invalid_input", m, "Check the fields and try again."} }
	switch {
	case s.Every != EveryOff && s.Every != EveryDay && s.Every != EveryWeek:
		return bad("Choose off, daily or weekly.")
	case !clockTime.MatchString(s.Time):
		return bad("The time must be like 03:30.")
	case s.Weekday < 0 || s.Weekday > 6:
		return bad("The weekday must be from 0 to 6.")
	case s.Keep < 1 || s.Keep > 60:
		return bad("Keep from 1 to 60 automatic backups.")
	case s.MaxBytes < 100*mb:
		return bad("The limit for all backups must be at least 100 MB.")
	}
	return nil
}

// Settings returns the user's choices. When they cannot be read, that is an
// error and not the defaults: old backups are removed by these numbers.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	out := DefaultSettings()
	v, err := s.Store.Setting(ctx, settingsKey)
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), &out)
	}
	if err != nil {
		return Settings{}, fmt.Errorf("read the backup settings: %w", err)
	}
	return out, nil
}

// SetSettings stores the user's choices.
func (s *Service) SetSettings(ctx context.Context, in Settings) error {
	if err := in.check(); err != nil {
		return err
	}
	old, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if in.Every != EveryOff && (old.Every != in.Every || old.Time != in.Time || old.Weekday != in.Weekday) {
		// A new schedule starts with its next time, not with a past one.
		if err := s.setAttempt(ctx, s.Now()); err != nil {
			return err
		}
	}
	b, _ := json.Marshal(in)
	if err := s.Store.SetSetting(ctx, settingsKey, string(b)); err != nil {
		return err
	}
	s.prune(in, "")
	s.changed()
	return nil
}

// attempt is when the schedule last made a backup or tried to.
func (s *Service) attempt(ctx context.Context) (time.Time, error) {
	v, err := s.Store.Setting(ctx, attemptKey)
	if err != nil || v == "" {
		return time.Time{}, err
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	return time.UnixMilli(ms).UTC(), err
}

func (s *Service) setAttempt(ctx context.Context, at time.Time) error {
	return s.Store.SetSetting(ctx, attemptKey, strconv.FormatInt(at.UnixMilli(), 10))
}

// slot returns the schedule's newest time at or before now (back) or its
// next time after now.
func (c Settings) slot(now time.Time, loc *time.Location, back bool) time.Time {
	var h, m int
	_, _ = fmt.Sscanf(c.Time, "%d:%d", &h, &m)
	l := now.In(loc)
	for i := 0; i <= 8; i++ {
		d := i
		if back {
			d = -i
		}
		t := time.Date(l.Year(), l.Month(), l.Day()+d, h, m, 0, 0, loc)
		if c.Every == EveryWeek && int(t.Weekday()) != c.Weekday {
			continue
		}
		if back && !t.After(now) || !back && t.After(now) {
			return t.UTC()
		}
	}
	return time.Time{}
}

// fixed is what the backups take that only the user or a restore can remove.
func (s *Service) fixed() (int64, error) {
	bs, err := s.List()
	var n int64
	for _, b := range bs {
		if b.Kind != KindAuto {
			n += b.Size
		}
	}
	return n, err
}

// roomFor refuses a new backup when the limit is used up by backups that
// are not removed by themselves.
func (s *Service) roomFor(ctx context.Context) (Settings, error) {
	c, err := s.Settings(ctx)
	if err != nil {
		return c, err
	}
	fixed, err := s.fixed()
	if err == nil && fixed >= c.MaxBytes {
		err = &Problem{"backup_limit", fmt.Sprintf("Your backups already take %s, and the limit is %s.", size(fixed), size(c.MaxBytes)),
			"Delete an old backup, or raise the limit."}
	}
	return c, err
}

// prune keeps the number and the size of backups inside their limits. Only
// automatic ones go; keep is never removed.
func (s *Service) prune(c Settings, keep string) {
	bs, err := s.List()
	if err != nil {
		s.Log.Error("backup: look for old ones", "err", err)
		return
	}
	var total int64
	var autos []Backup // newest first
	for _, b := range bs {
		total += b.Size
		if b.Kind == KindAuto {
			autos = append(autos, b)
		}
	}
	for i, b := range slices.Backward(autos) {
		if b.ID == keep || i < c.Keep && total <= c.MaxBytes {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir(), b.ID+FileExt)); err != nil {
			s.Log.Error("backup: remove an old one", "id", b.ID, "err", err)
			continue
		}
		total -= b.Size
		s.Log.Info("backup: removed an old one", "id", b.ID)
	}
}
