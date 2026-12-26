package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// fakeAPI replays SSE files in order and records request bodies.
type fakeAPI struct {
	t       *testing.T
	mu      sync.Mutex
	replies []func(w http.ResponseWriter, body map[string]any)
	bodies  []map[string]any
	headers []http.Header
	models  string
}

func (f *fakeAPI) sse(name string) func(http.ResponseWriter, map[string]any) {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		f.t.Fatal(err)
	}
	return func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.Write(b)
	}
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/models") {
		f.mu.Lock()
		f.headers = append(f.headers, r.Header.Clone())
		f.mu.Unlock()
		w.Write([]byte(f.models))
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.bodies = append(f.bodies, body)
	f.headers = append(f.headers, r.Header.Clone())
	if len(f.replies) == 0 {
		f.mu.Unlock()
		http.Error(w, `{"error":{"type":"test","message":"no more replies"}}`, 500)
		return
	}
	reply := f.replies[0]
	f.replies = f.replies[1:]
	f.mu.Unlock()
	reply(w, body)
}

func toolReply(id, name, input, stop string) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		part, _ := json.Marshal(input)
		fmt.Fprint(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10}}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":%q,\"name\":%q,\"input\":{}}}\n\n", id, name)
		fmt.Fprintf(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%s}}\n\n", part)
		fmt.Fprint(w, "data: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":%q},\"usage\":{\"output_tokens\":5}}\n\n", stop)
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}
}

func textAnswer(s string) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(s)
		fmt.Fprint(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10}}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%s}}\n\n", b)
		fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":5}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}
}

type host struct {
	mu     sync.Mutex
	events []runtime.Event
	perms  []runtime.PermissionRequest
	answer string
	note   string
	acorn  bool // the note is Acorn's
}

func (h *host) Emit(e runtime.Event) {
	h.mu.Lock()
	h.events = append(h.events, e)
	h.mu.Unlock()
}

func (h *host) RequestPermission(ctx context.Context, r runtime.PermissionRequest) runtime.PermissionDecision {
	h.mu.Lock()
	h.perms = append(h.perms, r)
	h.mu.Unlock()
	if h.answer == "" {
		return runtime.PermissionDecision{OptionID: "allow_once"}
	}
	return runtime.PermissionDecision{OptionID: h.answer, Note: h.note, FromAcorn: h.acorn}
}

func (h *host) text(ch string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var b strings.Builder
	for _, e := range h.events {
		if d, ok := e.(runtime.TextDelta); ok && d.Channel == ch {
			b.WriteString(d.Text)
		}
	}
	return b.String()
}

func TestAnthropicReplayAndLoop(t *testing.T) {
	f := &fakeAPI{t: t}
	f.replies = append(f.replies, f.sse("anthropic_tool_use.sse"), f.sse("anthropic_text.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	work := t.TempDir()
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Provider: "anthropic", Model: "claude-opus-5-5", Options: map[string]string{"effort": "high"}},
		RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, APIKey: "sk-ant-test", Client: srv.Client()}, ProviderKind: "anthropic"})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{BotID: "b", WorkDir: work, SystemPrompt: "You are Pip."}, h); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "make a file"}}, Handoff: &runtime.Handoff{Summary: "Earlier: bees."}})
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != "end_turn" || res.FinalText != "Done: the file says acorn-42." {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a.txt")); strings.TrimSpace(string(b)) != "acorn-42" {
		t.Errorf("a.txt = %q", b)
	}
	// Request 1: headers, thinking, effort, tools, handoff.
	b0 := f.bodies[0]
	if f.headers[0].Get("x-api-key") != "sk-ant-test" || f.headers[0].Get("anthropic-version") == "" {
		t.Error("headers")
	}
	th, _ := b0["thinking"].(map[string]any)
	oc, _ := b0["output_config"].(map[string]any)
	if th["type"] != "adaptive" || oc["effort"] != "high" || b0["stream"] != true {
		t.Errorf("thinking/effort: %v %v", th, oc)
	}
	if !strings.Contains(fmt.Sprint(b0["system"]), "You are Pip.") || len(b0["tools"].([]any)) != 6 {
		t.Errorf("system/tools: %v", b0["system"])
	}
	if !strings.Contains(mustJSON(b0["messages"]), "acorn_handoff") {
		t.Error("handoff missing")
	}
	// Request 2: thinking block with signature replayed, tool_result with output.
	msgs := mustJSON(f.bodies[1]["messages"])
	for _, want := range []string{`"signature":"EqQBCkYIBxgCKkB"`, `"type":"tool_result"`, `"tool_use_id":"toolu_01A"`, `acorn-42`, `"thinking":"The user wants a file."`} {
		if !strings.Contains(msgs, want) {
			t.Errorf("request 2 missing %s: %s", want, msgs)
		}
	}
	if len(h.perms) != 1 || h.perms[0].ToolCall.Kind != "execute" || !strings.Contains(h.perms[0].ToolCall.Title, "echo acorn") {
		t.Errorf("perms: %+v", h.perms)
	}
	if h.text("thought") != "The user wants a file." || h.text("message") != "Let me create it.Done: the file says acorn-42." {
		t.Errorf("text: %q / %q", h.text("thought"), h.text("message"))
	}
	var statuses []string
	var usage runtime.Usage
	for _, e := range h.events {
		switch e := e.(type) {
		case runtime.ToolCall:
			statuses = append(statuses, e.Status)
		case runtime.Usage:
			usage = e
		}
	}
	if strings.Join(statuses, ",") != "pending,in_progress,completed" {
		t.Errorf("statuses %v", statuses)
	}
	if usage.InputTokens != 912+950 || usage.OutputTokens != 83 || usage.ContextWindow != 1000000 {
		t.Errorf("usage %+v", usage)
	}
}

func TestMain(m *testing.M) {
	retryBase = 10 * time.Millisecond
	os.Exit(m.Run())
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestDeniedToolAndAlwaysAllow(t *testing.T) {
	f := &fakeAPI{t: t}
	f.replies = append(f.replies, f.sse("anthropic_tool_use.sse"), f.sse("anthropic_text.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	work := t.TempDir()
	h := &host{answer: "reject_once"}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: work}, h)
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(work, "a.txt")); err == nil {
		t.Error("denied command ran")
	}
	if !strings.Contains(mustJSON(f.bodies[1]["messages"]), "The user denied this action.") {
		t.Error("denial not reported to model")
	}
	// What the user wrote with the denial is in the tool result.
	h3 := &host{answer: "reject_once", note: "Move it to archive instead."}
	f.replies = append(f.replies, f.sse("anthropic_tool_use.sse"), f.sse("anthropic_text.sse"))
	r3 := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r3.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h3)
	r3.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "x"}}})
	if got := mustJSON(f.bodies[len(f.bodies)-1]["messages"]); !strings.Contains(got, "Move it to archive instead.") || !strings.Contains(got, "do not run the denied action") {
		t.Errorf("the note did not reach the model: %s", got)
	}
	// Words of Acorn are not told as the user's.
	h4 := &host{answer: "reject_once", note: "This is turned off.", acorn: true}
	f.replies = append(f.replies, f.sse("anthropic_tool_use.sse"), f.sse("anthropic_text.sse"))
	r4 := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r4.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h4)
	r4.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "x"}}})
	if got := mustJSON(f.bodies[len(f.bodies)-1]["messages"]); !strings.Contains(got, "This is turned off.") || strings.Contains(got, "The user denied") {
		t.Errorf("Acorn's own reason: %s", got)
	}
	if _, ok := any(r3).(runtime.DenialNoter); !ok {
		t.Error("the native runtime must say that it delivers denial notes")
	}
	// allow_always: the second call of the same tool does not ask again.
	h2 := &host{answer: "allow_always"}
	f.replies = append(f.replies, f.sse("anthropic_tool_use.sse"), f.sse("anthropic_tool_use.sse"), f.sse("anthropic_text.sse"))
	r2 := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r2.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h2)
	r2.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "x"}}})
	if len(h2.perms) != 1 {
		t.Errorf("asked %d times", len(h2.perms))
	}
}

func TestOpenAIReplayLoop(t *testing.T) {
	f := &fakeAPI{t: t}
	f.replies = append(f.replies, f.sse("openai_tool_calls.sse"), f.sse("openai_text.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	work := t.TempDir()
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Provider: "openai", Model: "gpt-5", Options: map[string]string{"effort": "xhigh"}},
		RuntimeOptions{Provider: &OpenAICompat{Kind: "openai", BaseURL: srv.URL, APIKey: "sk-test", Client: srv.Client()}, ProviderKind: "openai"})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: work, SystemPrompt: "sys"}, h)
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "save hello"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalText != "Saved notes/b.txt." {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "notes", "b.txt")); string(b) != "hello" {
		t.Errorf("file %q", b)
	}
	if f.headers[0].Get("Authorization") != "Bearer sk-test" || f.bodies[0]["reasoning_effort"] != "high" {
		t.Errorf("auth/effort: %v", f.bodies[0]["reasoning_effort"])
	}
	m := mustJSON(f.bodies[1]["messages"])
	for _, want := range []string{`"role":"system"`, `"tool_calls":[{`, `"id":"call_abc"`, `"role":"tool"`, `"tool_call_id":"call_abc"`, `Wrote 5 bytes`} {
		if !strings.Contains(m, want) {
			t.Errorf("missing %s in %s", want, m)
		}
	}
	var diff *runtime.Diff
	for _, e := range h.events {
		if tc, ok := e.(runtime.ToolCall); ok && tc.Diff != nil {
			diff = tc.Diff
		}
	}
	if diff == nil || diff.NewText != "hello" || h.text("thought") != "Need a file." {
		t.Errorf("diff %+v thought %q", diff, h.text("thought"))
	}
}

func TestStreamErrorAndRetry(t *testing.T) {
	f := &fakeAPI{t: t}
	calls := 0
	f.replies = append(f.replies,
		func(w http.ResponseWriter, _ map[string]any) {
			calls++
			w.WriteHeader(529)
			w.Write([]byte(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`))
		},
		f.sse("anthropic_overloaded.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	a := &Anthropic{BaseURL: srv.URL, Client: srv.Client()}
	_, err := a.Chat(context.Background(), ChatRequest{Model: "claude-opus-5-5", Messages: []Message{{Role: "user", Parts: []Part{{Type: "text", Text: "hi"}}}}}, nil)
	ae, ok := err.(*APIError)
	if calls != 1 || !ok || ae.Type != "overloaded_error" {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	// Non-retryable error comes back at once with the API message.
	f.replies = append(f.replies, func(w http.ResponseWriter, _ map[string]any) {
		w.WriteHeader(401)
		w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`))
	})
	_, err = a.Chat(context.Background(), ChatRequest{Model: "m", Messages: []Message{{Role: "user", Parts: []Part{{Type: "text", Text: "hi"}}}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid x-api-key") || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
}

func TestCancelDuringStream(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h)
	go func() {
		for h.text("message") == "" {
			time.Sleep(10 * time.Millisecond)
		}
		r.Cancel(context.Background())
	}()
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "x"}}})
	if err != nil || res.StopReason != runtime.StopCancelled {
		t.Fatalf("%v %+v", err, res)
	}
	hist := r.history
	if len(hist) != 2 || !strings.Contains(hist[1].TextOf(), "partial") {
		t.Errorf("history %+v", hist)
	}
}

func TestMCPToolsOverHTTP(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "acorn-test", Version: "1"}, nil)
	type in struct {
		Content string `json:"content"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "memory_save", Description: "Save a memory"}, func(ctx context.Context, req *mcp.CallToolRequest, a in) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "saved: " + a.Content}}}, nil, nil
	})
	var gotAuth string
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return server }, nil)
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		handler.ServeHTTP(w, r)
	}))
	defer mcpSrv.Close()

	f := &fakeAPI{t: t}
	f.replies = append(f.replies, func(w http.ResponseWriter, body map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"acorn__memory_save","input":{}}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"content\":\"likes teal\"}"}}

data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}

data: {"type":"message_stop"}

`)
	}, f.sse("anthropic_text.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}})
	_, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir(), MCPServers: []runtime.MCPServer{
		{Name: "acorn", URL: mcpSrv.URL, Headers: map[string]string{"Authorization": "Bearer bot-token"}},
		{Name: "broken", URL: "http://127.0.0.1:1/mcp"},
	}}, h)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "remember"}}}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer bot-token" {
		t.Errorf("auth header %q", gotAuth)
	}
	if !strings.Contains(mustJSON(f.bodies[1]["messages"]), "saved: likes teal") {
		t.Error("tool result missing")
	}
	tools := mustJSON(f.bodies[0]["tools"])
	if !strings.Contains(tools, `"name":"acorn__memory_save"`) {
		t.Errorf("tools %s", tools)
	}
	var sawAcorn, sawWarn bool
	for _, e := range h.events {
		switch e := e.(type) {
		case runtime.ToolCall:
			if e.Kind == "acorn" && e.Server == "acorn" && e.Tool == "memory_save" {
				sawAcorn = true
			}
		case runtime.Notice:
			sawWarn = sawWarn || strings.Contains(e.Text, "broken")
		}
	}
	if !sawAcorn || !sawWarn || len(h.perms) != 0 {
		t.Errorf("acorn=%v warn=%v perms=%d", sawAcorn, sawWarn, len(h.perms))
	}
}

// OpenAI refuses a whole request for one name over 64 characters.
func TestToolNamesStayShortAndApart(t *testing.T) {
	used := map[string]bool{}
	conn := &mcpConn{name: strings.Repeat("s", 40)}
	for range 12 {
		name := mcpTool(conn, &mcp.Tool{Name: strings.Repeat("t", 70)}, used).def.Name
		if len(name) > 64 {
			t.Errorf("%d characters: %s", len(name), name)
		}
	}
	if len(used) != 12 {
		t.Errorf("%d names for 12 tools", len(used))
	}
}

func TestProviderService(t *testing.T) {
	f := &fakeAPI{t: t, models: `{"data":[{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5","max_input_tokens":1000000},{"id":"claude-haiku-4-5","display_name":"Claude Haiku 4.5","max_input_tokens":200000}],"has_more":false}`}
	srv := httptest.NewServer(f)
	defer srv.Close()
	store := memoryKeys{}
	var checked []string
	s := NewProviderService(store, ServiceOptions{HTTPClient: srv.Client(), CheckVoice: func(_ context.Context, rec ProviderRecord) error {
		checked = append(checked, rec.ID+" "+rec.APIKey+" "+rec.BaseURL)
		if rec.ID == domain.ProviderElevenLabs {
			return errors.New("ElevenLabs did not accept the key")
		}
		return nil
	}})
	ctx := context.Background()
	list, _ := s.List(ctx)
	if len(list) != 6 || list[0].ID != "anthropic" || list[0].Configured || list[4].ID != domain.ProviderElevenLabs || list[4].Purpose != domain.PurposeVoice || list[5].ID != VoiceServerID || list[5].Purpose != domain.PurposeVoice {
		t.Fatalf("%+v", list)
	}
	key, base := "sk-ant-"+"api03-abcdefgh1234", srv.URL
	info, err := s.Put(ctx, "anthropic", domain.ProviderInput{APIKey: &key, BaseURL: &base})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Configured || *info.KeyHint != "sk-ant-…1234" || len(info.Models) != 2 || *info.Models[0].ContextWindow != 1000000 || len(info.Models[0].Options) != 1 || len(info.Models[1].Options) != 0 {
		t.Fatalf("%+v", info)
	}
	if f.headers[0].Get("x-api-key") != key {
		t.Error("key not sent")
	}
	if _, err := s.Put(ctx, "my-llm", domain.ProviderInput{APIKey: &key}); err == nil {
		t.Error("custom without base URL accepted")
	}
	b := "http://localhost:11434/v1"
	if info, err := s.Put(ctx, "my-llm", domain.ProviderInput{BaseURL: &b}); err != nil || info.Kind != domain.ProviderOpenAICompatible {
		t.Fatalf("%+v %v", info, err)
	}
	// The speech server of the user works without a key, too.
	if info, err := s.Put(ctx, VoiceServerID, domain.ProviderInput{BaseURL: &base}); err != nil || !info.Configured || info.LastError != nil {
		t.Fatalf("%+v %v", info, err)
	}
	if info, err := s.Put(ctx, domain.ProviderElevenLabs, domain.ProviderInput{APIKey: &key}); err != nil || info.LastError == nil || *info.LastError != "ElevenLabs did not accept the key" {
		t.Fatalf("%+v %v", info, err)
	}
	if want := []string{VoiceServerID + "  " + base, domain.ProviderElevenLabs + " " + key + " "}; !slices.Equal(checked, want) {
		t.Errorf("checked %q, want %q", checked, want)
	}
	for id, address := range map[string]string{VoiceServerID: "http://me:secret@nas:8000", domain.ProviderElevenLabs: base} {
		var p *runtime.Problem
		if _, err := s.Put(ctx, id, domain.ProviderInput{BaseURL: &address}); !errors.As(err, &p) || p.Code != "invalid_base_url" {
			t.Errorf("%s at %s: %v", id, address, err)
		}
	}
	rt, err := s.Factory().New(runtime.Brain{Kind: "api", Provider: "anthropic", Model: "claude-opus-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.(*Runtime).window() != 1000000 {
		t.Error("window from model list not used")
	}
	if _, err := s.Factory().New(runtime.Brain{Kind: "api", Provider: "openai", Model: "gpt-5"}); err == nil {
		t.Error("unconfigured provider accepted")
	}
	if err := s.Delete(ctx, "anthropic"); err != nil {
		t.Fatal(err)
	}
	gone, _ := s.Get(ctx, "anthropic")
	if gone.Configured {
		t.Error("still configured")
	}
	js, _ := json.Marshal(gone)
	for _, k := range []string{`"baseUrl":null`, `"keyHint":null`, `"lastError":null`, `"models":[]`} {
		if !strings.Contains(string(js), k) {
			t.Errorf("json missing %s: %s", k, js)
		}
	}
}

func TestOpenRouterModels(t *testing.T) {
	f := &fakeAPI{t: t, models: `{"data":[{"id":"anthropic/claude-opus-5-5","name":"Anthropic: Claude Opus 5.5","context_length":1000000,"supported_parameters":["tools","reasoning"]},{"id":"x/no-tools","name":"No tools","context_length":8000,"supported_parameters":["temperature"]}]}`}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := &OpenAICompat{Kind: "openrouter", BaseURL: srv.URL, APIKey: "k", Client: srv.Client()}
	models, err := p.Models(context.Background())
	if err != nil || len(models) != 1 || *models[0].ContextWindow != 1000000 || len(models[0].Options) != 1 {
		t.Fatalf("%v %+v", err, models)
	}
}

func TestOpenRouterUsageCost(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":120,\"completion_tokens\":8,\"prompt_tokens_details\":{\"cached_tokens\":100},\"cost\":0.00042}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	p := &OpenAICompat{Kind: "openrouter", BaseURL: srv.URL, APIKey: "k", Client: srv.Client()}
	resp, err := p.Chat(context.Background(), ChatRequest{Model: "openai/gpt-5", Messages: []Message{{Role: "user", Parts: []Part{{Type: "text", Text: "x"}}}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	u := resp.Usage
	if u.InputTokens != 120 || u.CacheReadTokens != 100 || u.OutputTokens != 8 || !u.CostKnown || u.CostUSD != 0.00042 {
		t.Fatalf("usage = %+v", u)
	}
	if inc, _ := body["usage"].(map[string]any); inc["include"] != true {
		t.Fatalf("request asked for no usage: %v", body["usage"])
	}
}

func TestKeyHintShortKeys(t *testing.T) {
	for _, k := range []string{"x", "ab", "abcd", "abcde", "abcdefgh", "sk-abcdefghijkl"} {
		if h := keyHint(k); h == nil || *h == "" {
			t.Fatalf("%q: no hint", k)
		}
	}
	if h := keyHint("abcd"); *h != "…" {
		t.Fatalf("short key shown: %q", *h)
	}
}

// web_fetch goes through the client that keeps to the websites of the bot.
func TestWebFetchUsesTheClientOfTheBot(t *testing.T) {
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{}})
	pages := t.TempDir()
	if err := os.WriteFile(filepath.Join(pages, "a.txt"), []byte("a page of the bot"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := runtime.SessionConfig{WorkDir: t.TempDir(), WebClient: func(*http.Client) *http.Client {
		return &http.Client{Transport: http.NewFileTransport(http.Dir(pages))}
	}}
	if _, _, err := r.Open(t.Context(), cfg, &host{}); err != nil {
		t.Fatal(err)
	}
	for _, tl := range r.tools {
		if tl.def.Name == "web_fetch" {
			if res := tl.run(t.Context(), json.RawMessage(`{"url":"https://example.com/a.txt"}`)); !strings.Contains(res.Text, "a page of the bot") {
				t.Fatal(res.Text)
			}
			return
		}
	}
	t.Fatal("no web_fetch")
}

func windowOf(tokens int) func(string) int { return func(string) int { return tokens } }

// memoryKeys is a KeyStore without a database.
type memoryKeys map[string]ProviderRecord

func (m memoryKeys) ListProviders(context.Context) ([]ProviderRecord, error) {
	return slices.Collect(maps.Values(m)), nil
}

func (m memoryKeys) GetProvider(_ context.Context, id string) (ProviderRecord, bool, error) {
	r, ok := m[id]
	return r, ok, nil
}

func (m memoryKeys) PutProvider(_ context.Context, rec ProviderRecord) error {
	m[rec.ID] = rec
	return nil
}

func (m memoryKeys) DeleteProvider(_ context.Context, id string) error {
	delete(m, id)
	return nil
}
