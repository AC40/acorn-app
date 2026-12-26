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
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// openAIFake is an OpenAI with both APIs: it answers each request from a
// list and records what it got.
type openAIFake struct {
	paths   []string
	bodies  []map[string]any
	replies []func(w http.ResponseWriter)
}

func (f *openAIFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var body map[string]any
	json.Unmarshal(b, &body)
	f.paths, f.bodies = append(f.paths, r.URL.Path), append(f.bodies, body)
	if len(f.replies) == 0 {
		http.Error(w, `{"error":{"message":"no more replies"}}`, 400)
		return
	}
	reply := f.replies[0]
	f.replies = f.replies[1:]
	reply(w)
}

func sse(events ...string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			fmt.Fprintf(w, "data: %s\n\n", e)
		}
	}
}

func refuse(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { http.Error(w, body, status) }
}

func itemDone(item string) string { return `{"type":"response.output_item.done","item":` + item + `}` }

const (
	aThought = `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"Need a file."}],"encrypted_content":"SEALED"}`
	aWord    = `{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"I write it.","annotations":[]}],"phase":"commentary"}`
	aCall    = `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"write_file","arguments":"{\"path\":\"b.txt\",\"content\":\"hello\"}","status":"completed"}`
	aAnswer  = `{"type":"message","id":"msg_2","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Saved.","annotations":[]}],"phase":"final_answer"}`
	aUsage   = `{"type":"response.completed","response":{"usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":100,"cache_write_tokens":15},"output_tokens":9}}}`
)

func openAIRuntime(t *testing.T, f http.Handler, h *host, model string) (*Runtime, string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	work := t.TempDir()
	p := NewProvider(ProviderRecord{Kind: domain.ProviderOpenAI, BaseURL: srv.URL + "/v1", APIKey: "sk-test"}, srv.Client())
	r := NewRuntime(runtime.Brain{Kind: "api", Provider: "openai", Model: model, Options: map[string]string{"effort": "xhigh"}}, RuntimeOptions{Provider: p, ProviderKind: "openai"})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: work, SystemPrompt: "sys"}, h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, work
}

func TestResponsesKeepReasoningBetweenSteps(t *testing.T) {
	f := &openAIFake{replies: []func(http.ResponseWriter){
		sse(`{"type":"response.reasoning_summary_part.added"}`, `{"type":"response.reasoning_summary_text.delta","delta":"Need a file."}`, itemDone(aThought),
			`{"type":"response.output_text.delta","delta":"I write "}`, `{"type":"response.output_text.delta","delta":"it."}`, itemDone(aWord), itemDone(aCall), aUsage),
		sse(`{"type":"response.output_text.delta","delta":"Saved."}`, itemDone(aAnswer), aUsage),
		sse(itemDone(aAnswer), aUsage),
	}}
	h := &host{}
	r, work := openAIRuntime(t, f, h, "gpt-6-luna")
	runTurn(t, r, "save hello")
	if b, _ := os.ReadFile(filepath.Join(work, "b.txt")); string(b) != "hello" {
		t.Errorf("file %q", b)
	}
	runTurn(t, r, "again")

	b0 := f.bodies[0]
	if f.paths[0] != "/v1/responses" || b0["store"] != false || !strings.HasPrefix(fmt.Sprint(b0["instructions"]), "sys") {
		t.Errorf("request: %s %v %v", f.paths[0], b0["store"], b0["instructions"])
	}
	if got := mustJSON(b0["reasoning"]); got != `{"effort":"high","summary":"auto"}` {
		t.Errorf("reasoning %s", got)
	}
	if tool := b0["tools"].([]any)[0].(map[string]any); tool["strict"] != false || tool["name"] == nil {
		t.Errorf("tool %v", tool)
	}
	// The items go back as they came, in every later request, before the result.
	var want []any
	json.Unmarshal([]byte("["+aThought+","+aWord+","+aCall+"]"), &want)
	for _, n := range []int{1, 2} {
		in := f.bodies[n]["input"].([]any)
		if got := mustJSON(in[1:4]); got != mustJSON(want) {
			t.Errorf("request %d: %s", n+1, got)
		}
		if out := in[4].(map[string]any); out["type"] != "function_call_output" || out["call_id"] != "call_1" || !strings.Contains(fmt.Sprint(out["output"]), "Wrote 5 bytes") {
			t.Errorf("result: %v", out)
		}
	}
	if h.text("thought") != "Need a file." || !strings.HasPrefix(h.text("message"), "I write it.Saved.") {
		t.Errorf("text: %q / %q", h.text("thought"), h.text("message"))
	}
	var u runtime.Usage
	for _, e := range h.events {
		if x, ok := e.(runtime.Usage); ok {
			u = x
			break
		}
	}
	if u.InputTokens != 240 || u.CacheReadTokens != 200 || u.CacheWriteTokens != 30 || u.OutputTokens != 18 {
		t.Errorf("usage of the first turn %+v", u)
	}
}

// chatOK is an answer of chat completions.
var chatOK = sse(`{"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}`, "[DONE]")

func TestResponsesFallBackToChat(t *testing.T) {
	for name, no := range map[string]func(http.ResponseWriter){
		"no such address": refuse(404, `404 page not found`),
		"not implemented": refuse(501, `{"error":{"message":"not implemented"}}`),
		"model":           refuse(400, `{"error":{"message":"This model is only supported in v1/chat/completions and not in v1/responses."}}`),
	} {
		f := &openAIFake{replies: []func(http.ResponseWriter){no, chatOK, chatOK}}
		r, _ := openAIRuntime(t, f, &host{}, "gpt-4.1")
		runTurn(t, r, "one")
		runTurn(t, r, "two")
		// It asks once and then knows.
		if got := strings.Join(f.paths, " "); got != "/v1/responses /v1/chat/completions /v1/chat/completions" {
			t.Errorf("%s: %s", name, got)
		}
	}
	// Any other error stays what it is.
	f := &openAIFake{replies: []func(http.ResponseWriter){refuse(401, `{"error":{"message":"bad key"}}`), chatOK}}
	r, _ := openAIRuntime(t, f, &host{}, "gpt-4.1")
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("one")}); err == nil || !strings.Contains(err.Error(), "bad key") || len(f.paths) != 1 {
		t.Errorf("%v %v", err, f.paths)
	}
}

func TestResponsesWithoutSummaries(t *testing.T) {
	f := &openAIFake{replies: []func(http.ResponseWriter){
		refuse(400, `{"error":{"message":"Your organization must be verified to generate reasoning summaries."}}`), sse(itemDone(aAnswer), aUsage), sse(itemDone(aAnswer), aUsage)}}
	r, _ := openAIRuntime(t, f, &host{}, "gpt-6-luna")
	runTurn(t, r, "one")
	runTurn(t, r, "two")
	var got []string
	for _, b := range f.bodies {
		got = append(got, mustJSON(b["reasoning"]))
	}
	if strings.Join(got, " ") != `{"effort":"high","summary":"auto"} {"effort":"high"} {"effort":"high"}` {
		t.Errorf("%v", got)
	}
}

func TestResponsesEnds(t *testing.T) {
	word := `{"type":"response.output_text.delta","delta":"Half"}`
	for name, c := range map[string]struct {
		events     []string
		stop, fail string
	}{
		"length":     {[]string{word, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`}, "max_tokens", ""},
		"filter":     {[]string{word, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}`}, "refusal", ""},
		"failed":     {[]string{word, `{"type":"response.failed","response":{"error":{"code":"server_error","message":"overloaded"}}}`}, "", "overloaded"},
		"error":      {[]string{word, `{"type":"error","code":"insufficient_quota","message":"no credit"}`}, "", "no credit"},
		"broken off": {[]string{word}, "", "broke off"},
	} {
		srv := httptest.NewServer(&openAIFake{replies: []func(http.ResponseWriter){sse(c.events...)}})
		p := &OpenAI{OpenAICompat: OpenAICompat{Kind: "openai", BaseURL: srv.URL, Client: srv.Client()}}
		out, err := p.Chat(context.Background(), ChatRequest{Model: "gpt-6-luna"}, nil)
		srv.Close()
		if out.StopReason != c.stop || out.Message.TextOf() != "Half" || (err == nil) != (c.fail == "") || (err != nil && !strings.Contains(err.Error(), c.fail)) {
			t.Errorf("%s: %+v %v", name, out, err)
		}
	}
}

// A history from chat completions works with the Responses API and the
// other way round, also after it was stored as JSON.
func TestHistoriesFitBothAPIs(t *testing.T) {
	result := Message{Role: "user", Parts: []Part{{Type: "tool_result", ToolID: "call_1", Text: "ok", Images: []Part{{MimeType: "image/png", Data: "AA"}}}, {Type: "text", Text: "go on"}}}
	fromChat := []Message{{Role: "assistant", Parts: []Part{{Type: "thinking", Text: "hm"}, {Type: "text", Text: "I write it."}, {Type: "tool_use", ToolID: "call_1", ToolName: "write_file", Input: json.RawMessage(`{"path":"b"}`)}}}, result}
	if got := mustJSON(toResponses(fromChat)); got != `[{"content":"I write it.","role":"assistant"},{"arguments":"{\"path\":\"b\"}","call_id":"call_1","name":"write_file","type":"function_call"},`+
		`{"call_id":"call_1","output":[{"text":"ok","type":"input_text"},{"image_url":"data:image/png;base64,AA","type":"input_image"}],"type":"function_call_output"},{"content":[{"text":"go on","type":"input_text"}],"role":"user"}]` {
		t.Errorf("chat to Responses: %s", got)
	}

	var parts []Part
	for _, it := range []string{aThought, aWord, aCall} {
		p, ok := partOf(json.RawMessage(it), "")
		if !ok {
			t.Fatal(it)
		}
		parts = append(parts, p)
	}
	var stored []Message
	json.Unmarshal([]byte(mustJSON([]Message{{Role: "assistant", Parts: parts}, result})), &stored)
	if got := mustJSON(toOpenAI("", stored)); strings.Contains(got, "SEALED") || !strings.Contains(got, `"content":"I write it."`) || !strings.Contains(got, `"id":"call_1"`) {
		t.Errorf("Responses to chat: %s", got)
	}
	if got := mustJSON(toResponses(stored)[:3]); got != "["+mustJSON(json.RawMessage(aThought))+","+aWord+","+aCall+"]" {
		t.Errorf("Responses to Responses: %s", got)
	}
	// Reasoning goes only with what it led to: not alone, and nothing of it
	// after the start of the history was replaced by a summary.
	if got := toResponses([]Message{{Role: "assistant", Parts: parts[:1]}}); len(got) != 0 {
		t.Errorf("lonely reasoning: %s", mustJSON(got))
	}
	if got := mustJSON(toResponses(withoutThinking(stored))); strings.Contains(got, "rs_1") || strings.Contains(got, "msg_1") || !strings.Contains(got, "I write it.") {
		t.Errorf("after a summary: %s", got)
	}
}

func TestOpenAIReasons(t *testing.T) {
	for id, want := range map[string]bool{"o3": true, "o4-mini": true, "gpt-5": true, "gpt-5.6-luna": true, "gpt-6.3-astra": true, "gpt-10": true,
		"gpt-4.1": false, "gpt-4o": false, "gpt-5-chat-latest": false, "omni": false, "ft:gpt-4o": false} {
		if openAIReasons(id) != want {
			t.Errorf("%s: %v", id, !want)
		}
	}
}
