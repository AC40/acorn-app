package connections

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/gateway"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

// A gateway call that fills {{secret:X}} sends X to a third party: in
// balanced and careful that needs a card (kind secret) or a rule.
func TestGatewaySecretPlaceholdersAsk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		now := domain.Now()
		bot := domain.Bot{ID: domain.NewID(), Handle: "x", Name: "X", ThreadID: domain.NewID(), ApprovalPreset: domain.PresetBalanced,
			CreatedAt: now, UpdatedAt: now}
		if err := st.CreateBot(ctx, bot); err != nil {
			t.Fatal(err)
		}
		c := withEngine(t, st, noInternet{})
		appr := c.Approvals
		in := func(args string) gateway.ApprovalInput {
			return gateway.ApprovalInput{Session: domain.ChatSession(bot.ID), TurnID: "t1", ConnectionName: "github", Tool: "create_issue", Args: json.RawMessage(args)}
		}

		// No placeholder: balanced allows a normal MCP call.
		if ok, _ := c.approve(ctx, in(`{"title":"hi"}`)); !ok {
			t.Fatal("plain call refused")
		}

		// Placeholders (one written with a JSON escape): a secret card.
		args := `{"auth":"{{secret:GITHUB_TOKEN}}","x":"{{secret:OTHER}}"}`
		if got := placeholderNames(json.RawMessage(args)); !reflect.DeepEqual(got, []string{"GITHUB_TOKEN", "OTHER"}) {
			t.Fatalf("names %v", got)
		}
		done := make(chan bool, 1)
		go func() { ok, _ := c.approve(ctx, in(args)); done <- ok }()
		synctest.Wait()
		pending, err := st.ApprovalRequests(ctx, domain.ApprovalPending, 10)
		if err != nil || len(pending) != 1 {
			t.Fatalf("%d approval cards for a secret placeholder, %v", len(pending), err)
		}
		p := pending[0]
		if p.Kind != approvals.KindSecret || p.Server != "github" || !strings.Contains(p.Title, "GITHUB_TOKEN, OTHER") || !strings.Contains(p.Title, "github") {
			t.Fatalf("card %+v", p)
		}
		// "Always allow" makes a rule for these secrets with this tool only.
		if _, err := appr.Decide(ctx, p.ID, domain.DecisionAllowAlways, "", "dev"); err != nil {
			t.Fatal(err)
		}
		if !<-done {
			t.Fatal("allowed card did not allow")
		}
		if ok, _ := c.approve(ctx, in(args)); !ok {
			t.Fatal("rule did not allow the same secrets")
		}
		cctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond) // nobody answers the card
		defer cancel()
		if ok, _ := c.approve(cctx, in(`{"auth":"{{secret:AWS_KEY}}"}`)); ok {
			t.Fatal("rule for GITHUB_TOKEN,OTHER allowed AWS_KEY")
		}

		// autonomous: no card.
		auto := domain.PresetAutonomous
		bot.ApprovalPreset = auto
		if err := st.UpdateBot(ctx, bot.ID, func(x *domain.Bot) error { *x = bot; return nil }); err != nil {
			t.Fatal(err)
		}
		if ok, _ := c.approve(ctx, in(`{"auth":"{{secret:AWS_KEY}}"}`)); !ok {
			t.Fatal("autonomous asked for a secret")
		}
	})
}
