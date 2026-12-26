package app

import (
	"fmt"
	"sync"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/sandbox"
	"acorn/internal/store"
)

// Two cards that the user answers at the same time both count.
func TestSiteGateKeepsEveryYes(t *testing.T) {
	ctx := t.Context()
	a, err := New(ctx, Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Full: true, RegistryURL: "-", AgentHome: t.TempDir(), SandboxMode: sandbox.ModeOff})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	now := domain.Now()
	bot := domain.Bot{ID: domain.NewID(), Handle: "ada", Name: "Ada", ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now,
		Permissions: domain.BotPermissions{Network: true, Internet: domain.InternetSites}}
	if err := a.Store.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if err := a.Engine.Sites.Allow(ctx, bot.ID, fmt.Sprintf("s%d.example", i)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := range n {
		if err := a.Engine.Sites.Check(ctx, bot.ID, fmt.Sprintf("www.s%d.example", i)); err != nil {
			t.Error(err)
		}
	}
}
