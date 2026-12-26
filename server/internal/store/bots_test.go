package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestBotKeepsVoiceAndFallback(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := domain.Now()
	b := domain.Bot{ID: "b", Handle: "ada", Name: "Ada", ThreadID: "t", CreatedAt: now, UpdatedAt: now,
		Voice: &domain.BotVoice{Name: "one"}, Fallback: &domain.Fallback{Mode: domain.FallbackOff}}
	if err := s.CreateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := s.Bot(ctx, "b")
	if err != nil || got.Voice == nil || got.Voice.Name != "one" || got.Fallback == nil || got.Fallback.Mode != domain.FallbackOff {
		t.Fatalf("%+v %v", got, err)
	}
	got.Voice, got.Fallback = nil, nil
	if err := s.UpdateBot(ctx, got.ID, func(x *domain.Bot) error { *x = got; return nil }); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Bot(ctx, "b"); err != nil || got.Voice != nil || got.Fallback != nil {
		t.Fatalf("%+v %v", got, err)
	}
}

// A change that comes too late must not look as if it was stored.
func TestUpdateOfADeletedBotIsNotFound(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b := newBot(t, s, "ada")
	if err := s.DeleteBot(ctx, b.ID, domain.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	b.Name, b.Voice = "Late", &domain.BotVoice{Name: "one"}
	if err := s.UpdateBot(ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if d, err := s.DeletedBot(ctx, b.ID); err != nil || d.Name != "ada" || d.Voice != nil {
		t.Fatalf("%+v %v", d, err)
	}
}

// Rights that cannot be read must not become "no limits".
func TestDamagedValueIsAnErrorThatNamesTheRow(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b := newBot(t, s, "ada")
	if _, err := s.db.Exec(`UPDATE bots SET permissions = '{"fil' WHERE id = ?`, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Bot(ctx, b.ID); err == nil || !strings.Contains(err.Error(), "bot "+b.ID) {
		t.Fatalf("Bot: %v", err)
	}
	if _, err := s.Bots(ctx); err == nil || !strings.Contains(err.Error(), "bot "+b.ID) {
		t.Fatalf("Bots: %v", err)
	}
}
