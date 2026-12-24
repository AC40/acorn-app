package native

import (
	"context"
	"errors"
	"strings"
	"testing"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// hooked is a scripted model that runs a hook during each call (before it
// answers), as if the user did something while the model was working.
type hooked struct {
	scripted
	during func(call int)
	calls  int
}

func (h *hooked) Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error) {
	h.calls++
	if h.during != nil {
		h.during(h.calls)
	}
	return h.scripted.Chat(ctx, req, onEvent)
}

func (h *hooked) Models(ctx context.Context) ([]acp.ModelInfo, error) { return nil, nil }

func steerText(text string) []runtime.ContentBlock {
	return []runtime.ContentBlock{{Type: "text", Text: text}}
}

func TestSteerGoesInWithToolResults(t *testing.T) {
	p := &hooked{scripted: scripted{replies: []ChatResponse{bash("t1", "echo hi"), say("done, and used blue")}}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, NoLastLook: true})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	p.during = func(call int) {
		if call == 1 {
			if err := r.Steer(context.Background(), steerText("STEER: use blue")); err != nil {
				t.Errorf("steer: %v", err)
			}
		}
	}
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("do it")})
	if err != nil || res.FinalText != "done, and used blue" {
		t.Fatalf("%v %+v", err, res)
	}
	if len(p.seen) != 2 {
		t.Fatalf("calls: %d", len(p.seen))
	}
	// The second call sees the tool result and the steer in one user message.
	last := p.seen[1][len(p.seen[1])-1]
	if last.Role != "user" || len(last.Parts) != 2 || last.Parts[0].Type != "tool_result" || last.Parts[1].Text != "STEER: use blue" {
		t.Fatalf("last message: %+v", last)
	}
}

func TestSteerAfterFinalAnswerContinuesTurn(t *testing.T) {
	p := &hooked{scripted: scripted{replies: []ChatResponse{say("first answer"), say("answer to the steer")}}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, NoLastLook: true})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	p.during = func(call int) {
		if call == 1 {
			_ = r.Steer(context.Background(), steerText("STEER: and also this"))
		}
	}
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("do it")})
	if err != nil || res.FinalText != "answer to the steer" {
		t.Fatalf("%v %+v", err, res)
	}
	msgs := p.seen[1]
	if got := lastUserText(msgs); got != "user: STEER: and also this" {
		t.Fatalf("last message: %q", got)
	}
	if msgs[len(msgs)-2].Role != "assistant" || !strings.Contains(msgs[len(msgs)-2].TextOf(), "first answer") {
		t.Fatalf("the first answer is not in the history: %+v", msgs)
	}
}

// A steer the stopped turn did not reach is in the history of the next one.
func TestSteerKeptWhenTurnStops(t *testing.T) {
	p := &hooked{scripted: scripted{replies: []ChatResponse{say("half an answer"), say("ok")}}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, NoLastLook: true})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	p.during = func(call int) {
		if call == 1 {
			if err := r.Steer(context.Background(), steerText("STEER: use blue")); err != nil {
				t.Errorf("steer: %v", err)
			}
			_ = r.Cancel(context.Background())
		}
	}
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("do it")})
	if err != nil {
		t.Fatalf("%v %+v", err, res)
	}
	if len(p.seen) != 1 {
		t.Fatalf("the stopped turn went on: %d calls", len(p.seen))
	}
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("next")}); err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, m := range p.seen[1] {
		all = append(all, m.TextOf())
	}
	joined := strings.Join(all, "|")
	if !strings.Contains(joined, "STEER: use blue") || strings.Index(joined, "STEER: use blue") > strings.Index(joined, "next") {
		t.Fatalf("the steer is not before the next question: %q", joined)
	}
}

func TestSteerWithoutTurn(t *testing.T) {
	p := &hooked{scripted: scripted{replies: []ChatResponse{say("ok")}}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	if !r.CanSteer() {
		t.Fatal("the API brain should steer")
	}
	if err := r.Steer(context.Background(), steerText("x")); !errors.Is(err, runtime.ErrNoTurn) {
		t.Fatalf("idle: %v", err)
	}
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("do it")}); err != nil {
		t.Fatal(err)
	}
	if err := r.Steer(context.Background(), steerText("x")); !errors.Is(err, runtime.ErrNoTurn) {
		t.Fatalf("after the turn: %v", err)
	}
}
