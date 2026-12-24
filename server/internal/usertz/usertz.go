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
		return fmt.Errorf("the time zone must be an IANA name like Europe/Berlin")
	}
	if _, err := time.LoadLocation(name); err != nil {
		return fmt.Errorf("unknown time zone %q", name)
	}
	return s.SetSetting(ctx, SettingKey, name)
}

// Name returns the user's time zone as an IANA name, or "" when nothing is
// known (then times are UTC).
func Name(ctx context.Context, s Settings) string {
	if s != nil {
		if v, err := s.Setting(ctx, SettingKey); err == nil && v != "" {
			if _, err := time.LoadLocation(v); err == nil {
				return v
			}
		}
	}
	return serverZone()
}

// Location returns the user's time zone; UTC when nothing is known.
func Location(ctx context.Context, s Settings) *time.Location {
	if n := Name(ctx, s); n != "" {
		if loc, err := time.LoadLocation(n); err == nil {
			return loc
		}
	}
	return time.UTC
}

// Label names a location for prompts: the IANA name, or "UTC".
func Label(loc *time.Location) string {
	if loc == nil || loc == time.UTC || loc.String() == "" || loc.String() == "Local" {
		return "UTC"
	}
	return loc.String()
}

// serverZone is the IANA name of the server's zone, or "" when it is UTC or
// has no name.
func serverZone() string {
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
		return ""
	}
	if _, err := time.LoadLocation(name); err != nil {
		return ""
	}
	return name
}
