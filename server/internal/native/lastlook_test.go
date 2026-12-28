package native

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

type scripted struct {
	replies []ChatResponse
	seen    [][]Message
	asked   []ChatRequest
}

func (s *scripted) Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error) {
	s.seen, s.asked = append(s.seen, append([]Message(nil), req.Messages...)), append(s.asked, req)
	if len(s.replies) == 0 {
		return ChatResponse{}, &APIError{Status: 500, Message: "no more replies"}
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	if t := r.Message.TextOf(); t != "" && onEvent != nil {
		onEvent(StreamEvent{Type: "text", Text: t})
	}
	return r, nil
}

func (s *scripted) Models(ctx context.Context) ([]domain.ModelInfo, error) { return nil, nil }

func say(text string) ChatResponse {
	return ChatResponse{Message: Message{Role: "assistant", Parts: []Part{{Type: "text", Text: text}}}, StopReason: "end_turn"}
}

func bash(id, command string) ChatResponse {
	in, _ := json.Marshal(map[string]string{"command": command})
	return ChatResponse{Message: Message{Role: "assistant", Parts: []Part{{Type: "tool_use", ToolID: id, ToolName: "bash", Input: in}}}, StopReason: "tool_use"}
}

func runScript(t *testing.T, h *host, opts RuntimeOptions, replies ...ChatResponse) (*scripted, runtime.TurnResult) {
	t.Helper()
	p := &scripted{replies: replies}
	opts.Provider = p
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, opts)
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h)
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "do it"}}})
	if err != nil {
		t.Fatal(err)
	}
	return p, res
}

func lastUserText(msgs []Message) string {
	m := msgs[len(msgs)-1]
	return m.Role + ": " + m.TextOf()
}

func TestLastLookMakesTheModelTryAgain(t *testing.T) {
	h := &host{}
	p, res := runScript(t, h, RuntimeOptions{},
		bash("t1", "exit 3"),
		say("It failed, I could not do it."),
		bash("t2", "echo fixed"),
		say("Done: fixed."))
	if res.FinalText != "Done: fixed." || len(p.seen) != 4 {
		t.Fatalf("final %q after %d calls", res.FinalText, len(p.seen))
	}
	if got := lastUserText(p.seen[2]); !strings.HasPrefix(got, "user: [Check from Acorn") || !strings.Contains(got, "ALL_DONE") {
		t.Fatalf("the model was not asked: %s", got)
	}
	if got := h.text("message"); got != "It failed, I could not do it.Done: fixed." {
		t.Errorf("the user saw %q", got)
	}
}

func TestLastLookAnswerIsHidden(t *testing.T) {
	h := &host{}
	p, res := runScript(t, h, RuntimeOptions{},
		bash("t1", "exit 3"),
		say("The host does not exist, so I could not fetch it."),
		say("ALL_DONE"),
		say("second turn"))
	if res.FinalText != "The host does not exist, so I could not fetch it." || len(p.seen) != 3 {
		t.Fatalf("final %q after %d calls", res.FinalText, len(p.seen))
	}
	if got := h.text("message"); strings.Contains(got, "ALL_DONE") || strings.Contains(got, "Check from Acorn") {
		t.Errorf("the user saw %q", got)
	}
}

func TestLastLookAsksForTheAnswerAfterMoreWork(t *testing.T) {
	h := &host{}
	p, res := runScript(t, h, RuntimeOptions{},
		bash("t1", "exit 3"),
		say("It failed."),
		bash("t2", "echo fixed"),
		say("ALL_DONE"),
		say("It works now: fixed."))
	if res.FinalText != "It works now: fixed." || len(p.seen) != 5 {
		t.Fatalf("final %q after %d calls", res.FinalText, len(p.seen))
	}
	if got := lastUserText(p.seen[4]); !strings.Contains(got, "Write the answer for the user now") {
		t.Fatalf("the model was not asked for the answer: %s", got)
	}
	if got := h.text("message"); got != "It failed.It works now: fixed." {
		t.Errorf("the user saw %q", got)
	}
}

func TestLastLookWithACompaction(t *testing.T) {
	h := &host{}
	p := &scripted{replies: []ChatResponse{bash("t1", "head -c 9000 /dev/zero | tr '\\0' x; exit 3"), say("It failed. " + strings.Repeat("why ", 2500)), say("SUMMARY"), say("ALL_DONE")}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, WindowOf: windowOf(6000)})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h)
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("do it")})
	if err != nil || !strings.HasPrefix(res.FinalText, "It failed.") || len(p.seen) != 4 {
		t.Fatalf("%.40q %v after %d calls", res.FinalText, err, len(p.seen))
	}
	if hist := mustJSON(r.history); !strings.Contains(hist, "SUMMARY") || strings.Contains(hist, "Check from Acorn") || strings.Contains(hist, "ALL_DONE") {
		t.Errorf("history: %.2000s", hist)
	}
}

func TestLastLookLimits(t *testing.T) {
	p, res := runScript(t, &host{}, RuntimeOptions{},
		bash("t1", "exit 3"), say("failed"), bash("t2", "exit 4"), say("still failed"))
	if res.FinalText != "still failed" || len(p.seen) != 4 {
		t.Errorf("once: final %q after %d calls", res.FinalText, len(p.seen))
	}
	p, _ = runScript(t, &host{}, RuntimeOptions{}, bash("t1", "echo ok"), say("done"))
	if len(p.seen) != 2 {
		t.Errorf("no failure: %d calls", len(p.seen))
	}
	p, _ = runScript(t, &host{answer: "reject_once"}, RuntimeOptions{}, bash("t1", "rm -rf x"), say("You denied it."))
	if len(p.seen) != 2 {
		t.Errorf("denied: %d calls", len(p.seen))
	}
}

func TestLastLookCountsPerTurn(t *testing.T) {
	p := &scripted{replies: []ChatResponse{bash("t1", "exit 3"), say("failed"), say("ALL_DONE"), say("hello")}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	for i, want := range []string{"failed", "hello"} {
		res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "go"}}})
		if err != nil || res.FinalText != want {
			t.Fatalf("turn %d: %q %v", i+1, res.FinalText, err)
		}
	}
	if len(p.seen) != 4 {
		t.Fatalf("%d calls", len(p.seen))
	}
	for _, m := range p.seen[3] {
		if strings.Contains(m.TextOf(), "Check from Acorn") || strings.Contains(m.TextOf(), "ALL_DONE") {
			t.Errorf("history keeps the hidden exchange: %s", m.TextOf())
		}
	}
}
