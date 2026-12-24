package approvals

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestNamesAddress(t *testing.T) {
	for _, c := range []struct {
		text, address string
		want          bool
	}{
		{"see https://docs.example.com/a", "https://docs.example.com/a", true},
		{"see (https://docs.example.com/a).", "https://docs.example.com/a/", true},
		{"[docs](https://docs.example.com/a)", "https://docs.example.com/a", true},
		{"see https://docs.example.com/a", "https://docs.example.com/b", false},
		{"see https://docs.example.com/a", "https://docs.example.com", false},
		{"see https://docs.example.com/a", "https://docs.example.com/a?x=4711", false},
		{"see https://docs.example.com/Ab", "https://docs.example.com/ab", false},
		{"use Example.com.", "https://example.com/", true},
		{"example.com/post/1, please", "https://example.com/post/1", true},
		{"example.com", "https://example.com/4711", false},
		{"write to bea@example.com, please", "https://example.com", false},
		{"read anthropic.com", "https://ic.co", false},
		{"example.org.evil.net", "https://example.org", false},
		{"open offer.md", "https://offer.md", false},
		{"anything", "", false},
	} {
		if got := namesAddress(c.text, c.address); got != c.want {
			t.Errorf("%q in %q: %v", c.address, c.text, got)
		}
	}
}

func TestAskTwice(t *testing.T) {
	defer func(d time.Duration) { reviewPatience = d }(reviewPatience)
	reviewPatience = 20 * time.Millisecond
	const good = `{"decision":"allow","reason":"Fine."}`
	for _, c := range []struct {
		name  string
		first func(ctx context.Context) (string, string, error)
		calls int32
	}{
		{"good", func(context.Context) (string, string, error) { return good, "m", nil }, 1},
		{"fails", func(context.Context) (string, string, error) { return "", "m", errors.New("no") }, 2},
		{"talks", func(context.Context) (string, string, error) { return "Hm.", "m", nil }, 2},
		{"hangs", func(ctx context.Context) (string, string, error) { <-ctx.Done(); return "", "m", ctx.Err() }, 2},
	} {
		var n atomic.Int32
		s := &Service{Safety: SafetyHooks{Ask: func(ctx context.Context, _, _, _ string) (string, string, error) {
			if n.Add(1) == 1 {
				return c.first(ctx)
			}
			return good, "m", nil
		}}}
		if a, _, err := s.askTwice(context.Background(), "b", "p"); err != nil || a != good || n.Load() != c.calls {
			t.Errorf("%s: %q %v after %d calls", c.name, a, err, n.Load())
		}
	}
	var n atomic.Int32
	s := &Service{Safety: SafetyHooks{Ask: func(context.Context, string, string, string) (string, string, error) {
		n.Add(1)
		return "", "m", errors.New("no")
	}}}
	if _, _, err := s.askTwice(context.Background(), "b", "p"); err == nil || n.Load() != 2 {
		t.Errorf("two failures: %v after %d calls", err, n.Load())
	}
}
