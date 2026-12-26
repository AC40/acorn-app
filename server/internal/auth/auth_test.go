package auth

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// gens is the token generation of each bot.
type gens map[string]int64

func (g gens) BotTokenGen(_ context.Context, id string) (int64, error) {
	n, ok := g[id]
	if !ok {
		return 0, store.ErrNotFound
	}
	return n, nil
}

func TestBotTokenNamesItsSession(t *testing.T) {
	ctx := context.Background()
	bt := NewBotTokens([]byte("key"), gens{"ADA": 1})
	for _, session := range []domain.Session{domain.ChatSession("ADA"), domain.ParseSession("ADA@GROUP"), domain.ParseSession("ADA@routine:R_1"), domain.ParseSession("ADA@side:front-1")} {
		tok, err := bt.For(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := bt.Session(ctx, tok); err != nil || got.BotID != "ADA" || got != session {
			t.Errorf("%s: got %q %v", session, got, err)
		}
	}
	chat, _ := bt.Token(ctx, "ADA")
	if bot, err := bt.Verify(ctx, chat); err != nil || bot != "ADA" {
		t.Errorf("the token of the chat: %q %v", bot, err)
	}
	if _, err := bt.Token(ctx, "NOBODY"); err == nil {
		t.Error("a bot that does not exist got a token")
	}
}

// A bot that was fooled may try to change its token: to be another bot, to
// act in another session, or to go on after the token was taken back.
func TestForgedBotTokens(t *testing.T) {
	ctx := context.Background()
	g := gens{"ADA": 1, "BEN": 1}
	bt := NewBotTokens([]byte("key"), g)
	tok, _ := bt.For(ctx, domain.ParseSession("ADA@GROUP"))
	p := strings.SplitN(tok, "_", 5) // acb, bot, generation, session, mac
	in := func(bot, gen, session, mac string) string {
		return fmt.Sprintf("acb_%s_%s_%s_%s", bot, gen, session, mac)
	}
	other, _ := NewBotTokens([]byte("another key"), g).For(ctx, domain.ParseSession("ADA@GROUP"))
	for what, forged := range map[string]string{
		"another bot":          in("BEN", p[2], p[3], p[4]),
		"a bot that is gone":   in("CAT", p[2], p[3], p[4]),
		"another session":      in(p[1], p[2], hex.EncodeToString([]byte("ADA")), p[4]),
		"the next generation":  in(p[1], "2", p[3], p[4]),
		"a session not in hex": in(p[1], p[2], "zz", p[4]),
		"no signature":         in(p[1], p[2], p[3], ""),
		"half a signature":     tok[:len(tok)-10],
		"parts are missing":    "acb_ADA_1",
		"no generation":        in(p[1], "x", p[3], p[4]),
		"signed with another key, from another server": other,
		"a device token": strings.Replace(tok, "acb_", "acd_", 1),
		"nothing":        "",
	} {
		if session, err := bt.Session(ctx, forged); !errors.Is(err, ErrBadToken) || session != (domain.Session{}) {
			t.Errorf("%s: got %q %v", what, session, err)
		}
	}

	g["ADA"] = 2 // rotated
	if _, err := bt.Verify(ctx, tok); !errors.Is(err, ErrBadToken) {
		t.Errorf("a token from before the rotation still works: %v", err)
	}
	// Whoever keeps the old token cannot lift it into the new generation.
	if _, err := bt.Verify(ctx, in(p[1], "2", p[3], p[4])); !errors.Is(err, ErrBadToken) {
		t.Errorf("an old signature works in the new generation: %v", err)
	}
	fresh, _ := bt.For(ctx, domain.ParseSession("ADA@GROUP"))
	if _, err := bt.Verify(ctx, fresh); err != nil {
		t.Errorf("the new token: %v", err)
	}
}

func TestDeviceTokensAndCodes(t *testing.T) {
	tok, hash := NewDeviceToken()
	again, _ := NewDeviceToken()
	if !strings.HasPrefix(tok, "acd_") || len(tok) < 40 || tok == again {
		t.Errorf("tokens %q %q", tok, again)
	}
	if hash != HashToken(tok) || strings.Contains(hash, tok[4:]) {
		t.Errorf("hash %q of %q", hash, tok)
	}
	if a, b := NewKey(), NewKey(); len(a) != 64 || a == b {
		t.Errorf("keys %q %q", a, b)
	}
	six := regexp.MustCompile(`^\d{6}$`)
	for range 200 { // a tenth of them begins with 0
		if c := NewPairingCode(); !six.MatchString(c) {
			t.Fatalf("code %q", c)
		}
	}
}

func TestWhoIsInTheContext(t *testing.T) {
	ctx := context.Background()
	if BotFrom(ctx) != "" || DeviceFrom(ctx) != "" {
		t.Error("nobody signed in, but there is somebody")
	}
	ctx = WithDevice(ctx, "mac")
	if BotFrom(ctx) != "" || DeviceFrom(ctx) != "mac" {
		t.Errorf("a device counts as a bot: %q %q", BotFrom(ctx), DeviceFrom(ctx))
	}
}
