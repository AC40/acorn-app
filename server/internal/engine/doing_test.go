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
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		h := r.Host()
		for i, kind := range []string{"read", "search", "execute", "edit", "other"} {
			h.Emit(runtime.ToolCall{ID: string(rune('a' + i)), Title: kind, Kind: kind, Status: "completed"})
		}
		h.Emit(runtime.TextDelta{Channel: "thought", Text: "hm"})
		r.Say("done now")
		return runtime.TurnResult{StopReason: "end_turn"}, nil
	})
	b := e.bot("ada", domain.BotPermissions{Shell: true})
	sub, _, _, _ := e.bus.Subscribe(0, 4096)
	defer sub.Close()
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 1 && e.idle(b) })
	var got []string
	for len(sub.C) > 0 {
		ev := <-sub.C
		if ev.Type != events.TypeBotStatus {
			continue
		}
		var st struct {
			Status domain.BotStatus `json:"status"`
		}
		_ = json.Unmarshal(ev.Data, &st)
		if s := st.Status.State + " " + st.Status.Doing; len(got) == 0 || got[len(got)-1] != s {
			got = append(got, s)
		}
	}
	want := []string{"idle ", "thinking ", "working reading", "working computer", "working writing", "working ", "thinking ", "thinking writing", "idle "}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
