package approvals

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func TestRuleSuggestions(t *testing.T) {
	svc, st, b := newService(t)
	ctx := context.Background()
	b.ApprovalPreset = domain.PresetCareful
	if err := st.UpdateBot(ctx, b.ID, func(x *domain.Bot) error { x.ApprovalPreset = b.ApprovalPreset; return nil }); err != nil {
		t.Fatal(err)
	}
	// A doubt of the check keeps the offer off the card, and here no check answers.
	if err := svc.SetSafetySettings(ctx, domain.SafetySettings{Review: domain.ReviewOff, Strict: true}); err != nil {
		t.Fatal(err)
	}
	now := domain.Now()
	put := func(r Request, n int, by string, change func(*domain.ApprovalRequest)) {
		t.Helper()
		r.BotID = b.ID
		for i := range n {
			ar := svc.newRequest(ctx, r, now.Add(-time.Duration(i+1)*time.Hour))
			ar.State, ar.DecidedBy = domain.ApprovalAllowed, &by
			if change != nil {
				change(&ar)
			}
			if err := st.CreateApprovalRequest(ctx, ar); err != nil {
				t.Fatal(err)
			}
		}
	}
	list := func() []domain.RuleSuggestion {
		t.Helper()
		xs, err := svc.RuleSuggestions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return xs
	}
	command := func(c string) Request { return Request{Kind: "execute", Title: "Run", Preview: c} }
	risky := []Request{
		command("rm -rf build"), command("git push origin main"),
		{Kind: "mcp", Server: "acorn", Tool: "email_send", Class: classEmail, Preview: "a@example.com"},
		{Kind: KindApple, Server: "acorn", Tool: "message_send", Class: classAsUser, Preview: "hi"},
		{Kind: KindSecret, Server: "acorn", Tool: "secret_get", Preview: "KEY", Input: []byte(`{"names":["KEY"]}`)},
		{Kind: "delete", Preview: "/data/a.txt"}, {Kind: "computer", Tool: "computer_click", Server: "acorn", Class: classControls},
		{Kind: "mcp", Server: "linear", Tool: "delete_issue"}, {Kind: "mcp", Server: "slack", Tool: "post_message"},
		{Kind: "mcp", Server: "acorn", Tool: "bot_update", Class: classSteers}, {Kind: "mcp", Server: "acorn", Tool: "says_nothing"},
	}
	for _, r := range risky {
		put(r, 7, "Mac", nil)
	}
	put(command("ls a"), 4, "Mac", nil)
	put(command("ls a"), 1, domain.DecidedByReviewer, nil)
	put(command("ls b"), 6, "Mac", nil)
	put(command("ls b"), 1, "Mac", func(r *domain.ApprovalRequest) { r.State = domain.ApprovalDenied })
	put(command("ls c"), 6, "Mac", func(r *domain.ApprovalRequest) { r.CreatedAt = now.Add(-31 * 24 * time.Hour) })
	if xs := list(); len(xs) != 0 {
		t.Fatalf("%+v", xs)
	}
	put(command("ls notes"), 5, "Mac", nil)
	xs := list()
	if len(xs) != 1 || xs[0].Count != 5 || xs[0].Match.Pattern != "ls notes" || !xs[0].Match.Exact || xs[0].Choice != ChoiceExact {
		t.Fatalf("%+v", xs)
	}

	// One card offers it, the next one does not.
	ask := func(c string) *domain.RuleSuggestion {
		t.Helper()
		r := command(c)
		r.BotID = b.ID
		done := make(chan Decision, 1)
		go func() { done <- svc.Check(ctx, r) }()
		card := pendingOne(t, svc)
		if _, err := svc.Decide(ctx, card.ID, domain.DecisionAllowOnce, "", "Mac"); err != nil {
			t.Fatal(err)
		}
		<-done
		return card.Suggestion
	}
	if g := ask("ls notes"); g == nil || g.ID != xs[0].ID {
		t.Fatalf("%+v", g)
	}
	if g := ask("ls notes"); g != nil {
		t.Fatal("offered twice")
	}
	if g := ask("rm -rf build"); g != nil {
		t.Fatal("offered for deleting")
	}
	// The no counts for good.
	if rule, err := svc.AnswerSuggestion(ctx, xs[0].ID, false); rule != nil || err != nil {
		t.Fatal(rule, err)
	}
	if ask("ls notes") != nil || len(list()) != 0 {
		t.Fatal("offered after a no")
	}
	if _, err := svc.AnswerSuggestion(ctx, xs[0].ID, true); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}

	// A yes makes exactly that rule, and nothing is left to suggest.
	put(command("ls other"), 5, "Mac", nil)
	rule, err := svc.AnswerSuggestion(ctx, list()[0].ID, true)
	if err != nil || rule.Match.Pattern != "ls other" || domain.Deref(rule.BotID) != b.ID {
		t.Fatal(rule, err)
	}
	r := command("ls other")
	r.BotID = b.ID
	if a := actionOf(t, svc, r); a != domain.ActionAllow || len(list()) != 0 {
		t.Fatal(a)
	}
	// Whoever deletes it does not hear about it again.
	if err := st.DeleteRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	if len(list()) != 1 {
		t.Fatal("the test proves nothing")
	}
	if rule, err = svc.AnswerSuggestion(ctx, list()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	if len(list()) != 0 {
		t.Fatal("suggested again")
	}
}

// A list of suggestions that is not complete must not look like one.
func TestSuggestionsSayWhenTheyCannotBeRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	st, err := store.Open(context.Background(), storetest.File(t, path), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	b := testBot()
	b.ApprovalPreset = domain.PresetCareful
	ctx := context.Background()
	if err := st.CreateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	svc := New(testDeps(st, events.NewBus(100)))
	for range suggestAfter {
		ar := svc.newRequest(ctx, Request{BotID: b.ID, Kind: KindExecute, Preview: "ls notes"}, domain.Now())
		ar.State, ar.DecidedBy = domain.ApprovalAllowed, domain.Ptr("Mac")
		if err := st.CreateApprovalRequest(ctx, ar); err != nil {
			t.Fatal(err)
		}
	}
	xs, err := svc.RuleSuggestions(ctx)
	if err != nil || len(xs) != 1 {
		t.Fatal(xs, err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`ALTER TABLE rule_suggestions RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RuleSuggestions(ctx); err == nil {
		t.Error("the list came without the answers of the user")
	}
	if _, err := svc.AnswerSuggestion(ctx, xs[0].ID, false); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Errorf("a no that was not kept: %v", err)
	}
}
