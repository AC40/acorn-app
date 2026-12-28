package usertz

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"acorn/internal/domain"
)

const SettingKey = "user_timezone"

type Settings interface {
	Setting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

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

func Location(ctx context.Context, s Settings) *time.Location {
	if v, err := s.Setting(ctx, SettingKey); err == nil && v != "" {
		if loc, err := time.LoadLocation(v); err == nil {
			return loc
		}
	}
	return serverZone()
}

func Label(loc *time.Location) string {
	if loc == nil || loc == time.UTC || loc.String() == "" || loc.String() == "Local" {
		return "UTC"
	}
	return loc.String()
}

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
