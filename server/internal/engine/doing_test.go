package engine_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/runtime"
)

// The status says what the bot does, for its avatar: each kind of work once,
// and nothing after the turn.
func TestStatusSaysWhatTheBotDoes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, everyKindOfWork)
	b := e.bot("ada", domain.BotPermissions{Shell: true})
	sub, _, _, _ := e.bus.Subscribe(0, 4096)
	defer sub.Close()
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 && e.idle(b) })
	want := []string{"idle ", "thinking ", "working reading", "working computer", "working writing", "working ", "thinking ", "thinking writing", "idle "}
	if got := statesSeen(sub, events.TypeBotStatus); !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// The status of a group says the same of the member that answers.
func TestGroupStatusSaysWhatTheMemberDoes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, everyKindOfWork)
	g := e.group(e.bot("ana", domain.BotPermissions{Shell: true}), e.bot("ben", domain.BotPermissions{}))
	sub, _, _, _ := e.bus.Subscribe(0, 4096)
	defer sub.Close()
	e.sendGroup(g, engine.MessageInput{Text: "@ana go"})
	e.waitAnswers(g, 1)
	want := []string{"idle ", "thinking ", "working reading", "working computer", "working writing", "working ", "thinking ", "thinking writing"}
	got := statesSeen(sub, events.TypeGroupStatus)
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) || got[len(got)-1] != "idle " {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// everyKindOfWork is a turn with one step of each kind.
func everyKindOfWork(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	h := r.Host()
	for i, kind := range []string{"read", "search", "execute", "edit", "other"} {
		h.Emit(runtime.ToolCall{ID: string(rune('a' + i)), Title: kind, Kind: kind, Status: "completed"})
	}
	h.Emit(runtime.TextDelta{Channel: "thought", Text: "hm"})
	r.Say("done now")
	return runtime.TurnResult{StopReason: "end_turn"}, nil
}

// statesSeen lists the states with what the avatar shows, without repeats.
func statesSeen(sub *events.Sub, kind string) []string {
	var got []string
	for len(sub.C) > 0 {
		ev := <-sub.C
		if ev.Type != kind {
			continue
		}
		var st struct {
			Status struct{ State, Doing string } `json:"status"`
		}
		_ = json.Unmarshal(ev.Data, &st)
		if s := st.Status.State + " " + st.Status.Doing; len(got) == 0 || got[len(got)-1] != s {
			got = append(got, s)
		}
	}
	return got
}
