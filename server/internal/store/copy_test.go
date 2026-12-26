package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"acorn/internal/domain"
)

// A copy may do what the bot may do for good, and must not do what the bot
// must not do now.
func TestCopyOfABotGetsTheRulesThatHoldForIt(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := domain.Now()
	a, b := newBot(t, s, "ada"), newBot(t, s, "copy")
	hour := &domain.RuleEnds{From: now, At: domain.Ptr(now.Add(time.Hour))}
	for name, r := range map[string]domain.ApprovalRule{
		"allow":             {Action: domain.ActionAllow},
		"allow for an hour": {Action: domain.ActionAllow, Ends: hour},
		"deny":              {Action: domain.ActionDeny},
		"deny for an hour":  {Action: domain.ActionDeny, Ends: hour},
		"ask for an hour":   {Action: domain.ActionAsk, Ends: hour},
		"deny in a task":    {Action: domain.ActionDeny, Ends: &domain.RuleEnds{From: now, TaskID: "t"}},
		"deny in a turn":    {Action: domain.ActionDeny, Ends: &domain.RuleEnds{From: now, TurnID: "t"}},
		"deny that ended":   {Action: domain.ActionDeny, Ends: hour, EndedAt: &now},
	} {
		r.ID, r.BotID, r.Description, r.CreatedAt = domain.NewID(), &a.ID, name, now
		if err := s.CreateRule(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CopyBotAccess(ctx, a.ID, b.ID, now); err != nil {
		t.Fatal(err)
	}
	rules, err := s.Rules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rules {
		if *r.BotID != b.ID {
			continue
		}
		got = append(got, r.Description)
		if r.Description == "deny for an hour" && (r.Ends == nil || !r.Ends.At.Equal(*hour.At)) {
			t.Errorf("another end: %+v", r.Ends)
		}
	}
	slices.Sort(got)
	if want := []string{"allow", "ask for an hour", "deny", "deny for an hour"}; !slices.Equal(got, want) {
		t.Errorf("the copy got %q, want %q", got, want)
	}
}
