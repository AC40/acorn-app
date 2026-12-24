package engine_test

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

func TestSuggestNext(t *testing.T) {
	script := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "send next") {
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "\"Yes, book it\""}, nil
		}
		r.Say("Shall I book the 9:00 train?")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
	e := newEnvWith(t, script, nil, func(dir string, d *engine.Deps) {
		d.Models = func(context.Context, runtime.Brain) []string { return []string{"big", "haiku"} }
	})
	b := e.bot("scout", domain.BotPermissions{})
	// Nothing to follow yet.
	if s, err := e.eng.SuggestNext(e.ctx, b, b.ThreadID); err != nil || s != (engine.Suggestion{}) {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "Find a train"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the turn", func() bool { return e.idle(b) && count(e.items(b), domain.KindTurnSummary) == 1 })
	before := len(e.items(b))
	s, err := e.eng.SuggestNext(e.ctx, b, b.ThreadID)
	if err != nil || s.Text != "Yes, book it" || s.ItemID == "" {
		t.Fatalf("%+v %v", s, err)
	}
	side := e.fake.Last()
	if side.Brain.Model != "haiku" || len(side.Config().MCPServers) != 0 || side.Config().Env["ACORN_BOT_TOKEN"] != "" {
		t.Fatalf("side session %+v %+v", side.Brain, side.Config())
	}
	if p := fakeruntime.PromptText(side.Prompts()[0]); !strings.Contains(p, "User: Find a train") || !strings.Contains(p, "9:00 train?") {
		t.Fatalf("prompt %s", p)
	}
	if len(e.items(b)) != before {
		t.Fatal("the suggestion left something in the thread")
	}
	// The second device gets the same one without a second call.
	n := len(e.fake.Runtimes())
	if again, _ := e.eng.SuggestNext(e.ctx, b, b.ThreadID); again != s || len(e.fake.Runtimes()) != n {
		t.Fatalf("%+v, %d sessions, had %d", again, len(e.fake.Runtimes()), n)
	}
}
