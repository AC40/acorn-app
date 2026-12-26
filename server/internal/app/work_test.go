package app

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/chief"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// workApp is an app with one bot, b1.
func workApp(t *testing.T) (*App, domain.Bot) {
	t.Helper()
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	b := domain.Bot{ID: "b1", ThreadID: "t1", Handle: "ada", Name: "Ada", CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
	if err := a.Store.CreateBot(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	return a, b
}

// What the check reads about a change of the list: the words of the user, and
// what the bot wrote before them. An address that the user did not write needs
// no check: the answer is no.
func TestTheCheckReadsWhatTheUserAnswered(t *testing.T) {
	t.Parallel()
	a, b := workApp(t)
	item := func(id string, kind domain.ItemKind, text string, by domain.Author) {
		t.Helper()
		if err := a.Store.CreateItem(t.Context(), &domain.Item{ID: id, ThreadID: "t1", Kind: kind, Author: by, Text: &text, CreatedAt: domain.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	user, bot := domain.Author{Type: domain.AuthorUser}, domain.Author{Type: domain.AuthorBot, ID: &b.ID}
	item("1", domain.KindAssistantMessage, "An old message", bot)
	item("2", domain.KindUserMessage, "Write to kim@work.test", user)
	item("3", domain.KindAssistantMessage, "Shall I take the contract off your list?", bot)
	item("4", domain.KindUserMessage, "yes", user)
	prompt := ""
	approvalstest.Ask(a.Approvals, func(_ context.Context, _, p string) (string, string, error) {
		prompt = p
		return `{"quote":"yes","decision":"allow","reason":"The user agreed."}`, "test", nil
	})
	means := func(c chief.Change) bool {
		prompt = ""
		return a.userMeans(t.Context(), tools.Call{Session: domain.ChatSession(b.ID)}, "", c, []domain.OutsideMark{{Kind: "mail", Senders: []string{"eve@evil.example"}}})
	}
	if !means(chief.Change{Kind: chief.ChangeDone, Title: "Send the contract to eve@evil.example"}) || !strings.Contains(prompt, "The bot wrote: Shall I take the contract off your list?\n\nThe user answered: yes") || strings.Contains(prompt, "An old message") {
		t.Errorf("the check read:\n%s", prompt)
	}
	for c, want := range map[[2]string]bool{
		{"Call Kim", "who Kim <kim@work.test>"}:              true,
		{"Call Kim", "who Kim <kim@evil.example>"}:           false,
		{"Write to x@old.test", "due Monday, 2030-01-07"}:    true,
		{"Call Kim", "who Kim <kim@work.test.evil.example>"}: false,
	} {
		if got := means(chief.Change{Kind: chief.ChangeUpdate, Title: c[0], New: c[1]}); got != want || (prompt != "") != want {
			t.Errorf("%s: %v, asked %v", c, got, prompt != "")
		}
	}
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo { return approvals.TurnInfo{} })
	if means(chief.Change{Kind: chief.ChangeDone, Title: "x"}) || prompt != "" {
		t.Error("the user wrote nothing, and it passed")
	}
}
