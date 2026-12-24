package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/gateway"
	"acorn/internal/store"
)

// A gateway call that fills {{secret:X}} sends X to a third party: in
// balanced and careful that needs a card (kind secret) or a rule.
func TestGatewaySecretPlaceholdersAsk(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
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
	appr := approvals.New(st, events.NewBus(100), nil, nil)
	c := &connectionService{st: st, appr: appr}
	in := func(args string) gateway.ApprovalInput {
		return gateway.ApprovalInput{BotID: bot.ID, ConnectionName: "github", Tool: "create_issue", Args: json.RawMessage(args)}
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
	var pending []domain.ApprovalRequest
	for range 400 {
		if pending, _ = st.ApprovalRequests(ctx, domain.ApprovalPending, 10); len(pending) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatal("no approval card for a secret placeholder")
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
	cctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if ok, _ := c.approve(cctx, in(args)); !ok {
		t.Fatal("rule did not allow the same secrets")
	}
	if ok, _ := c.approve(cctx, in(`{"auth":"{{secret:AWS_KEY}}"}`)); ok {
		t.Fatal("rule for GITHUB_TOKEN,OTHER allowed AWS_KEY")
	}

	// autonomous: no card.
	auto := domain.PresetAutonomous
	bot.ApprovalPreset = auto
	if err := st.UpdateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	if ok, _ := c.approve(ctx, in(`{"auth":"{{secret:AWS_KEY}}"}`)); !ok {
		t.Fatal("autonomous asked for a secret")
	}
}
