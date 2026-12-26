package engine_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
)

func TestQuotesReachTheBrain(t *testing.T) {
	t.Parallel()
	e := newEnv(t, fakeruntime.Echo)
	b := e.bot("scout", domain.BotPermissions{})
	first, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "alpha\nbeta"})
	if err != nil {
		t.Fatal(err)
	}
	e.waitFor("first turn", func() bool { return e.idle(b) && count(e.items(b), domain.KindTurnSummary) == 1 })
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "In short?", Quotes: []engine.QuoteInput{
		{ItemID: first.ID, Quote: "alpha\nbeta", Comment: "explain this"},
		{File: &domain.QuotedFile{Root: "shared", Path: "/gone.md", FromLine: 7}, Quote: "seven"},
	}}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("second turn", func() bool { return e.idle(b) && count(e.items(b), domain.KindTurnSummary) == 2 })
	ps := e.fake.Last().Prompts()
	got := fakeruntime.PromptText(ps[len(ps)-1])
	for _, want := range []string{"The user quotes 2 passages", "1. From the user's own earlier message (#1):\n> alpha\n> beta\nComment: explain this",
		"2. From line 7 of", "gone.md", "> seven", "]\n\nIn short?"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

// Quotes of two members' messages: both answer.
func TestGroupQuotesRouteToTheirAuthors(t *testing.T) {
	t.Parallel()
	e, gb := newGroupEnv(t, nil)
	a, b, c := e.bot("ann", domain.BotPermissions{}), e.bot("ben", domain.BotPermissions{}), e.bot("cal", domain.BotPermissions{})
	g := e.group(a, b, c)
	if _, err := e.eng.SendGroupMessage(e.ctx, g.ID, engine.MessageInput{Text: "@everyone hello"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the round", func() bool { return len(gb.who()) == 3 && e.eng.GroupStatusOf(g.ID).State == domain.StateIdle })
	var quotes []engine.QuoteInput
	for _, it := range e.groupItems(g) {
		if it.Kind == domain.KindAssistantMessage && domain.Deref(it.Author.ID) != a.ID {
			quotes = append(quotes, engine.QuoteInput{ItemID: it.ID, Quote: "ok", Comment: "why?"})
		}
	}
	if len(quotes) != 2 {
		t.Fatalf("quotes %v", quotes)
	}
	if _, err := e.eng.SendGroupMessage(e.ctx, g.ID, engine.MessageInput{Quotes: quotes}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("two answers", func() bool { return len(gb.who()) == 5 })
	if got := strings.Join(gb.who()[3:], " "); got != "ben cal" {
		t.Fatalf("answered: %s", got)
	}
	if p := gb.turn(3).prompt; !strings.Contains(p, "Comment: why?") {
		t.Fatalf("prompt %s", p)
	}
}
