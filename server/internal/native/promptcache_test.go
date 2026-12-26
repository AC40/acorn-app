package native

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"acorn/internal/runtime"
)

// cachingAPI behaves like Anthropic's prompt cache: a mark writes the start of
// the request up to it, and a later request reads the longest start it finds
// at one of its marks or up to 20 blocks before. Its answers call a tool as
// long as calls is not used up.
type cachingAPI struct {
	mu     sync.Mutex
	seen   map[string]bool
	usage  []ChatUsage
	calls  int
	bodies []string
}

func (c *cachingAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		Tools    []map[string]any
		System   []map[string]any
		Messages []struct {
			Role    string
			Content []map[string]any
		}
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	var blocks []map[string]any
	blocks = append(append(blocks, body.Tools...), body.System...)
	for _, m := range body.Messages {
		for _, b := range m.Content {
			b["role"] = m.Role
			blocks = append(blocks, b)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]bool{}
	}
	c.bodies = append(c.bodies, string(raw))
	starts, marks, all := []string{}, []int{}, ""
	for i, b := range blocks {
		if b["cache_control"] != nil {
			marks = append(marks, i)
			delete(b, "cache_control")
		}
		all += mustJSON(b)
		starts = append(starts, all)
	}
	read, wrote := 0, 0
	for _, m := range marks {
		for i := m; i >= 0 && i > m-20; i-- {
			if c.seen[starts[i]] {
				read = max(read, len(starts[i]))
				break
			}
		}
	}
	for _, m := range marks {
		c.seen[starts[m]] = true
		wrote = max(wrote, len(starts[m])-read)
	}
	c.usage = append(c.usage, ChatUsage{CacheReadTokens: read, CacheWriteTokens: wrote, InputTokens: len(all)})
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":%d,\"cache_read_input_tokens\":%d,\"cache_creation_input_tokens\":%d}}}\n\n", len(all)-read-wrote, read, wrote)
	fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"hm\",\"signature\":\"sig\"}}\n\n")
	stop := "end_turn"
	if c.calls > 0 {
		c.calls--
		stop = "tool_use"
		fmt.Fprintf(w, "data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"t%d\",\"name\":\"list_dir\"}}\n\n", len(c.bodies))
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\": \\\"<a>\\\"}\"}}\n\n")
	} else {
		fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\",\"text\":\"Done & dusted.\"}}\n\n")
	}
	fmt.Fprintf(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":%q},\"usage\":{\"output_tokens\":7}}\n\ndata: {\"type\":\"message_stop\"}\n\n", stop)
}

func runTurn(t *testing.T, r *Runtime, text string) {
	t.Helper()
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: text}}}); err != nil {
		t.Fatal(err)
	}
}

// Every step, every turn and the summary read all that was sent before from
// the cache; the cost counts what was read and written.
func TestPromptCacheOverStepsAndTurns(t *testing.T) {
	api := &cachingAPI{calls: 2}
	srv := httptest.NewServer(api)
	defer srv.Close()
	h := &host{}
	open := func(system string) *Runtime {
		r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-6"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()},
			PriceOf: func(_ string, u ChatUsage) (float64, bool) {
				return float64(u.InputTokens-u.CacheReadTokens-u.CacheWriteTokens) + float64(u.CacheReadTokens)/10, true
			}})
		work := t.TempDir()
		os.Mkdir(filepath.Join(work, "<a>"), 0o755) // what the calls list
		r.Open(context.Background(), runtime.SessionConfig{WorkDir: work, SystemPrompt: system}, h)
		return r
	}
	r := open("You are Pip.")
	runTurn(t, r, "first")
	runTurn(t, r, "second")
	if _, err := r.Summarize(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if len(api.usage) != 5 {
		t.Fatalf("%d requests", len(api.usage))
	}
	want := 0.0
	for i, u := range api.usage {
		if i > 0 && u.CacheReadTokens != api.usage[i-1].InputTokens {
			t.Errorf("request %d read %d of the %d sent before\n%s\n%s", i, u.CacheReadTokens, api.usage[i-1].InputTokens, api.bodies[i-1], api.bodies[i])
		}
		if u.CacheReadTokens+u.CacheWriteTokens != u.InputTokens {
			t.Errorf("request %d: a part is neither read nor written: %+v", i, u)
		}
		want += float64(u.CacheReadTokens) / 10
	}
	got := 0.0
	for _, e := range h.events {
		if u, ok := e.(runtime.Usage); ok {
			got += u.CostUSD
			if u.CostSource != "estimate" {
				t.Errorf("source %q", u.CostSource)
			}
		}
	}
	if diff := got - want; diff > 0.001 || diff < -0.001 {
		t.Errorf("cost %v, want %v", got, want)
	}
	// A session with other memories still reads the tools.
	open("You are Pip. You know more now.").Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "x"}}})
	if last := api.usage[len(api.usage)-1]; last.CacheReadTokens == 0 {
		t.Error("the tools were not read from the cache")
	}
}

// A question that nothing goes on from is not written to the cache.
func TestOneShotIsNotCached(t *testing.T) {
	api := &cachingAPI{}
	srv := httptest.NewServer(api)
	defer srv.Close()
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-6"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir(), SystemPrompt: "Judge.", Bare: true}, &host{})
	runTurn(t, r, "is this safe?")
	if n := strings.Count(api.bodies[0], "cache_control"); n != 1 || strings.Contains(api.bodies[0], `"text":"is this safe?","cache_control"`) {
		t.Errorf("%d marks: %s", n, api.bodies[0])
	}
}

// After a compaction no thinking from before it is sent: it is bound to the
// messages that are gone, and the API would refuse the request.
func TestCompactionDropsThinking(t *testing.T) {
	r := NewRuntime(runtime.Brain{Model: "claude-opus-5-6"}, RuntimeOptions{})
	r.history = []Message{
		{Role: "user", Parts: []Part{{Type: "text", Text: "a"}}},
		{Role: "assistant", Parts: []Part{{Type: "text", Text: "b"}}},
		{Role: "user", Parts: []Part{{Type: "text", Text: "c"}}},
		{Role: "assistant", Parts: []Part{{Type: "thinking", Text: "t", Signature: "s"}, {Type: "redacted_thinking", Data: "d"}, {Type: "tool_use", ToolID: "1", ToolName: "x"}}},
	}
	r.replaceWithSummary(2, "S")
	h := r.history
	if len(h) != 4 || len(h[3].Parts) != 1 || h[3].Parts[0].Type != "tool_use" || h[2].TextOf() != "c" {
		t.Errorf("%s", mustJSON(h))
	}
}

// A model that calls a tool instead of writing the summary is asked again
// without tools.
func TestSummaryAsksAgainWithoutTools(t *testing.T) {
	api := &cachingAPI{}
	srv := httptest.NewServer(api)
	defer srv.Close()
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-6"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	runTurn(t, r, "hello")
	api.calls = 1
	s, err := r.Summarize(context.Background(), "")
	if err != nil || s != "Done & dusted." || len(api.bodies) != 3 {
		t.Fatalf("%q %v after %d requests", s, err, len(api.bodies))
	}
	if last := api.bodies[2]; strings.Contains(last, `"tools"`) || strings.Contains(last, `"signature"`) {
		t.Errorf("tools or thinking in %s", last)
	}
}

func TestOpenRouterMarksOnlyClaude(t *testing.T) {
	f := &fakeAPI{t: t}
	srv := httptest.NewServer(f)
	defer srv.Close()
	for _, c := range []struct {
		kind, model string
		oneShot     bool
		marks       int
	}{
		{"openrouter", "anthropic/claude-sonnet-5.6", false, 2},
		{"openrouter", "anthropic/claude-sonnet-5.6", true, 1},
		{"openrouter", "openai/gpt-6-sol", false, 0},
		{"openai_compatible", "anthropic/claude-sonnet-5.6", false, 0},
	} {
		f.replies = append(f.replies, f.sse("openai_text.sse"))
		o := &OpenAICompat{Kind: c.kind, BaseURL: srv.URL, Client: srv.Client()}
		if _, err := o.Chat(context.Background(), ChatRequest{Model: c.model, System: "sys", OneShot: c.oneShot, Messages: []Message{{Role: "user", Parts: []Part{{Type: "text", Text: "hi"}}}}}, nil); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(mustJSON(f.bodies[len(f.bodies)-1]), "cache_control"); got != c.marks {
			t.Errorf("%+v: %d marks", c, got)
		}
	}
}
