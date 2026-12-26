package auth_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

type generation int64

func (g *generation) BotTokenGen(context.Context, string) (int64, error) { return int64(*g), nil }

// A token names one session of one bot, and stops with its generation.
func TestBotTokens(t *testing.T) {
	ctx := t.Context()
	gen := generation(1)
	tokens := auth.NewBotTokens([]byte("key"), &gen)
	chat, err := tokens.Token(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	group, _ := tokens.For(ctx, domain.GroupSession("ada", "team"))
	for token, session := range map[string]domain.Session{chat: domain.ChatSession("ada"), group: domain.GroupSession("ada", "team")} {
		if got, err := tokens.Session(ctx, token); err != nil || got != session {
			t.Errorf("%s: %s %v", session, got, err)
		}
	}
	other, _ := auth.NewBotTokens([]byte("other key"), &gen).Token(ctx, "ada")
	for name, token := range map[string]string{"changed": chat + "x", "of another key": other, "empty": "", "of another kind": "acd_1"} {
		if _, err := tokens.Verify(ctx, token); !errors.Is(err, auth.ErrBadToken) {
			t.Errorf("a token %s: %v", name, err)
		}
	}
	gen = 2
	if _, err := tokens.Verify(ctx, chat); !errors.Is(err, auth.ErrBadToken) {
		t.Errorf("a token of an old generation: %v", err)
	}
}

// A deleted bot has no valid token, and one that comes back needs a new one.
func TestTokenOfADeletedBot(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := domain.Now()
	b := domain.Bot{ID: domain.NewID(), Handle: "tok", Name: "Tok", ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := st.CreateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	tokens := auth.NewBotTokens([]byte("key"), st)
	old, err := tokens.Token(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := tokens.Verify(ctx, old); err != nil || id != b.ID {
		t.Fatalf("verify %q %v", id, err)
	}
	if err := st.DeleteBot(ctx, b.ID, domain.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Verify(ctx, old); err != auth.ErrBadToken {
		t.Fatal("token of a deleted bot accepted")
	}
	if err := st.RestoreBot(ctx, b.ID, b.Handle, domain.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Verify(ctx, old); err != auth.ErrBadToken {
		t.Fatal("token from before the deletion accepted")
	}
	fresh, err := tokens.Token(ctx, b.ID)
	if err != nil || fresh == "" {
		t.Fatalf("no new token: %v", err)
	}
	if _, err := tokens.Verify(ctx, fresh); err != nil {
		t.Fatal(err)
	}
}
