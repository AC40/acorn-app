package native

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"acorn/internal/runtime"
)

// A limit that a turn reaches stops it before its next model call, and what
// it cost so far is still counted.
func TestLimitStopsBetweenCalls(t *testing.T) {
	f := &fakeAPI{t: t}
	f.replies = append(f.replies, f.sse("openai_tool_calls.sse"), f.sse("openai_text.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	limit := errors.New("over")
	var asked []float64
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Provider: "openai", Model: "gpt-5"}, RuntimeOptions{
		Provider: &OpenAICompat{Kind: "openai", BaseURL: srv.URL, APIKey: "k", Client: srv.Client()}, ProviderKind: "openai",
		PriceOf: func(string, ChatUsage) (float64, bool) { return 3, true },
		MaySpend: func(_ context.Context, bot string, usd float64) error {
			if bot != "b1" {
				t.Errorf("asked for %q", bot)
			}
			asked = append(asked, usd)
			return limit
		}})
	r.Open(context.Background(), runtime.SessionConfig{BotID: "b1", WorkDir: t.TempDir()}, h)
	_, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "save hello"}}})
	if !errors.Is(err, limit) || len(asked) != 1 || asked[0] != 3 || len(f.bodies) != 1 {
		t.Fatalf("%v, asked %v, %d calls", err, asked, len(f.bodies))
	}
	var costs []float64
	for _, e := range h.events {
		if u, ok := e.(runtime.Usage); ok {
			costs = append(costs, u.CostUSD)
		}
	}
	if len(costs) != 1 || costs[0] != 3 {
		t.Errorf("counted %v", costs)
	}
}
