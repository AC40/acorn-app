// Package usertz knows the user's time zone. Apps report the zone of their
// device (PATCH /api/devices/me); until one has, the server's own zone is
// used when it is a named zone.
package usertz

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"acorn/internal/domain"
)

// SettingKey is the settings row that holds the IANA name.
const SettingKey = "user_timezone"

// Settings is the part of the store this package needs.
type Settings interface {
	Setting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Set stores the user's time zone. name must be an IANA name such as
// "Europe/Berlin".
func Set(ctx context.Context, s Settings, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || name == "Local" {
		return domain.Invalid("the time zone must be an IANA name like Europe/Berlin")
	}
	if _, err := time.LoadLocation(name); err != nil {
		return domain.Invalid(fmt.Sprintf("unknown time zone %q", name))
	}
	return s.SetSetting(ctx, SettingKey, name)
}

// Location returns the user's time zone; UTC when nothing is known.
func Location(ctx context.Context, s Settings) *time.Location {
	if v, err := s.Setting(ctx, SettingKey); err == nil && v != "" {
		if loc, err := time.LoadLocation(v); err == nil {
			return loc
		}
	}
	return serverZone()
}

// Label names a location for prompts: the IANA name, or "UTC".
func Label(loc *time.Location) string {
	if loc == nil || loc == time.UTC || loc.String() == "" || loc.String() == "Local" {
		return "UTC"
	}
	return loc.String()
}

// serverZone is the server's zone; UTC when the zone has no name.
func serverZone() *time.Location {
	name := os.Getenv("TZ")
	if name == "" {
		if b, err := os.ReadFile("/etc/timezone"); err == nil {
			name = strings.TrimSpace(string(b))
		}
	}
	if name == "" {
		if l, err := os.Readlink("/etc/localtime"); err == nil {
			if i := strings.Index(l, "zoneinfo/"); i >= 0 {
				name = l[i+len("zoneinfo/"):]
			}
		}
	}
	name = strings.TrimPrefix(name, ":")
	switch name {
	case "", "UTC", "Etc/UTC", "Local", "UCT", "Universal", "Zulu", "GMT", "Etc/GMT":
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}
