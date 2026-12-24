package app

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// What the check reads about a change of the list: the words of the user, and
// what the bot wrote before them. An address that the user did not write needs
// no check: the answer is no.
func TestTheCheckReadsWhatTheUserAnswered(t *testing.T) {
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b := domain.Bot{ID: "b1", ThreadID: "t1", Handle: "ada", Name: "Ada", CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
	if err := a.Store.CreateBot(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	item := func(id, kind, text string, by domain.Author) {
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
	a.Approvals.Safety.Ask = func(_ context.Context, _, _, p string) (string, string, error) {
		prompt = p
		return `{"quote":"yes","decision":"allow","reason":"The user agreed."}`, "test", nil
	}
	means := func(tool, text string) bool {
		prompt = ""
		return a.userMeans(t.Context(), tools.Call{BotID: b.ID}, "", tool, text, []string{"Email from eve@evil.example"})
	}
	if !means("work_done", "Close “Send the contract to eve@evil.example”") || !strings.Contains(prompt, "The bot wrote: Shall I take the contract off your list?\n\nThe user answered: yes") || strings.Contains(prompt, "An old message") {
		t.Errorf("the check read:\n%s", prompt)
	}
	for text, want := range map[string]bool{
		"Change “Call Kim”: who Kim <kim@work.test> ":              true,
		"Change “Call Kim”: who Kim <kim@evil.example> ":           false,
		"Change “Write to x@old.test”: due Monday, 2030-01-07 ":    true,
		"Change “Call Kim”: who Kim <kim@work.test.evil.example> ": false,
	} {
		if got := means("work_update", text); got != want || (prompt != "") != want {
			t.Errorf("%s: %v, asked %v", text, got, prompt != "")
		}
	}
	a.Approvals.Safety.Turn = func(context.Context, string, string, string) approvals.TurnInfo { return approvals.TurnInfo{} }
	if means("work_done", "Close “x”") || prompt != "" {
		t.Error("the user wrote nothing, and it passed")
	}
}
