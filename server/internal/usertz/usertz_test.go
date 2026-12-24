package usertz

import (
	"context"
	"testing"
	"time"
)

type mem map[string]string

func (m mem) Setting(ctx context.Context, key string) (string, error) { return m[key], nil }
func (m mem) SetSetting(ctx context.Context, key, value string) error { m[key] = value; return nil }

func TestSetAndRead(t *testing.T) {
	t.Setenv("TZ", "UTC")
	ctx := context.Background()
	s := mem{}
	if Name(ctx, s) != "" || Location(ctx, s) != time.UTC || Label(Location(ctx, s)) != "UTC" {
		t.Fatalf("unknown zone: %q", Name(ctx, s))
	}
	for _, bad := range []string{"", "Local", "Berlin time", "Europe/Nowhere"} {
		if Set(ctx, s, bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := Set(ctx, s, " Europe/Berlin "); err != nil {
		t.Fatal(err)
	}
	if Name(ctx, s) != "Europe/Berlin" || Label(Location(ctx, s)) != "Europe/Berlin" {
		t.Fatalf("zone %q", Name(ctx, s))
	}
	// A stored value that is no zone (hand-edited) falls back.
	s[SettingKey] = "nonsense"
	if Name(ctx, s) != "" {
		t.Fatalf("bad stored value used: %q", Name(ctx, s))
	}
}

func TestServerZoneIsTheFallback(t *testing.T) {
	t.Setenv("TZ", "America/New_York")
	if got := Name(context.Background(), mem{}); got != "America/New_York" {
		t.Fatalf("fallback %q", got)
	}
	t.Setenv("TZ", "Etc/UTC")
	if got := Name(context.Background(), mem{}); got != "" {
		t.Fatalf("UTC is not a user zone: %q", got)
	}
}
