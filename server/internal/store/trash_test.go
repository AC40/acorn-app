package store

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"acorn/internal/domain"
)

// The settings of a bot stay while it is in the trash, and go with it.
func TestPurgedBotLeavesNoSettings(t *testing.T) {
	s, ctx := openTest(t), t.Context()
	ada, bob := newBot(t, s, "ada"), newBot(t, s, "bob")
	for _, key := range []string{"fresh_session:" + ada.ID, "reactions_seen:" + ada.ID + "@group", "fresh_session:" + bob.ID, "theme"} {
		if err := s.SetSetting(ctx, key, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteBot(ctx, ada.ID, domain.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Setting(ctx, "fresh_session:"+ada.ID); err != nil || v != "x" {
		t.Fatalf("a bot in the trash can come back, and its setting is %q (%v)", v, err)
	}
	if err := s.PurgeBot(ctx, ada.ID); err != nil {
		t.Fatal(err)
	}
	left, err := s.SettingsWithPrefix(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(left)); !slices.Equal(got, []string{"fresh_session:" + bob.ID, "theme"}) {
		t.Fatalf("left: %v", got)
	}
	if err := s.PurgeBot(ctx, bob.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a live bot: %v", err)
	}
}
