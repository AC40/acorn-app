package app

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/native"
	"acorn/internal/store"
	"acorn/internal/usage"
)

func TestSearchKeyIsForBotsThatMayUseIt(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := domain.Now()
	var ids []string
	for _, h := range []string{"ada", "bob"} {
		b := domain.Bot{ID: domain.NewID(), Handle: h, Name: h, ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
		if err := st.CreateBot(ctx, b); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	a := &App{Store: st}
	if k := a.searchKey(ctx, ids[0], false); k != "" {
		t.Errorf("a key out of nowhere: %q", k)
	}
	if err := st.CreateSecret(ctx, domain.Secret{ID: domain.NewID(), Name: braveSecret, BotIDs: ids[:1], CreatedAt: now, UpdatedAt: now}, "BSA"); err != nil {
		t.Fatal(err)
	}
	if k := a.searchKey(ctx, ids[0], false); k != "BSA" {
		t.Errorf("ada gets %q", k)
	}
	if k := a.searchKey(ctx, ids[1], true); k != "" {
		t.Error("bob may not use the key and gets it")
	}
	if s, _ := st.Secret(ctx, braveSecret); s.UseCount != 0 {
		t.Error("looking counts as a use")
	}
	a.searchKey(ctx, ids[0], true)
	if s, _ := st.Secret(ctx, braveSecret); s.UseCount != 1 {
		t.Error("a search does not count as a use")
	}
}

func TestPriceOfCallAddsFees(t *testing.T) {
	a := &App{Prices: usage.NewPrices(usage.PriceDeps{File: filepath.Join(t.TempDir(), "prices.json"), Client: http.DefaultClient, On: func(context.Context) bool { return false }})}
	if usd, ok := a.priceOfCall("nobody-knows", native.ChatUsage{FeeUSD: 0.02}); !ok || usd != 0.02 {
		t.Error(usd, ok)
	}
	if _, ok := a.priceOfCall("nobody-knows", native.ChatUsage{InputTokens: 5}); ok {
		t.Error("a price for a model nobody knows")
	}
}
