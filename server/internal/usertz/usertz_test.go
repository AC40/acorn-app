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
	if got := Location(ctx, s); got != time.UTC || Label(got) != "UTC" {
		t.Fatalf("unknown zone: %q", got)
	}
	for _, bad := range []string{"", "Local", "Berlin time", "Europe/Nowhere"} {
		if Set(ctx, s, bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := Set(ctx, s, " Europe/Berlin "); err != nil {
		t.Fatal(err)
	}
	if got := Label(Location(ctx, s)); got != "Europe/Berlin" {
		t.Fatalf("zone %q", got)
	}
	// A stored value that is no zone (hand-edited) falls back.
	s[SettingKey] = "nonsense"
	if got := Location(ctx, s); got != time.UTC {
		t.Fatalf("bad stored value used: %q", got)
	}
}

func TestServerZoneIsTheFallback(t *testing.T) {
	t.Setenv("TZ", "America/New_York")
	if got := Location(context.Background(), mem{}).String(); got != "America/New_York" {
		t.Fatalf("fallback %q", got)
	}
	t.Setenv("TZ", "Etc/UTC")
	if got := Location(context.Background(), mem{}); got != time.UTC {
		t.Fatalf("a server in UTC: %q", got)
	}
}
