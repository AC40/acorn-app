package native

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

func chatOver(t *testing.T, kind, stream string) (ChatResponse, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, stream)
	}))
	defer srv.Close()
	p := NewProvider(ProviderRecord{Kind: kind, BaseURL: srv.URL}, srv.Client())
	return p.Chat(context.Background(), ChatRequest{Model: "m", Messages: []Message{userText("hi")}}, nil)
}

const (
	anthropicHello = `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}

`
	openaiHello = `data: {"choices":[{"delta":{"content":"Hel"}}]}

`
)

func TestAStreamThatBreaksOffIsAnError(t *testing.T) {
	for name, c := range map[string]struct{ kind, stream string }{
		"anthropic ends early":   {domain.ProviderAnthropic, anthropicHello},
		"an endpoint ends early": {domain.ProviderAnthropicCompatible, anthropicHello},
		"openai ends early":      {domain.ProviderOpenAICompatible, openaiHello},
		"anthropic broken data":  {domain.ProviderAnthropic, anthropicHello + "data: {\"type\":\n\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n"},
		"openai broken data":     {domain.ProviderOpenAICompatible, openaiHello + "data: {\"choices\":\n\ndata: [DONE]\n\n"},
	} {
		resp, err := chatOver(t, c.kind, c.stream)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%s: %v", name, err)
		}
		if resp.Message.TextOf() != "Hel" {
			t.Errorf("%s: the part that came is %q", name, resp.Message.TextOf())
		}
	}
	for _, end := range []string{"data: [DONE]\n\n", "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"} {
		if resp, err := chatOver(t, domain.ProviderOpenAICompatible, openaiHello+end); err != nil || resp.StopReason != "end_turn" {
			t.Errorf("%s: %+v %v", end, resp, err)
		}
	}
}

func TestAStreamWithOtherEventsIsWhole(t *testing.T) {
	for name, c := range map[string]struct{ kind, stream string }{
		"anthropic, an empty event": {domain.ProviderAnthropic, anthropicHello + "data:\n\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n"},
		"an endpoint, no reason":    {domain.ProviderAnthropicCompatible, anthropicHello + "data: {\"type\":\"message_stop\"}\n\n"},
		"openai, an empty event":    {domain.ProviderOpenAICompatible, "event: ping\ndata: \n\n" + openaiHello + "data: [DONE]\n\n"},
		"openai, thoughts as parts": {domain.ProviderOpenAICompatible, `data: {"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"hm"}]}]}}]}` + "\n\n" + openaiHello + "data: [DONE]\n\n"},
	} {
		if resp, err := chatOver(t, c.kind, c.stream); err != nil || resp.Message.TextOf() != "Hel" {
			t.Errorf("%s: %q %v", name, resp.Message.TextOf(), err)
		}
	}
}

func TestErrorsInsideAStreamHaveACause(t *testing.T) {
	for name, c := range map[string]struct{ kind, event, code, cause string }{
		"anthropic overloaded": {domain.ProviderAnthropic, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, "provider_error", runtime.CauseDown},
		"anthropic rate limit": {domain.ProviderAnthropic, `{"type":"error","error":{"type":"rate_limit_error","message":"slow"}}`, "provider_rate_limited", runtime.CauseDown},
		"an endpoint is busy":  {domain.ProviderAnthropicCompatible, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, "provider_error", runtime.CauseDown},
		"an endpoint, no key":  {domain.ProviderAnthropicCompatible, `{"type":"error","error":{"type":"authentication_error","message":"token expired"}}`, "provider_auth", runtime.CauseKey},
		"openrouter 502":       {domain.ProviderOpenRouter, `{"error":{"code":502,"message":"Provider disconnected"},"choices":[]}`, "provider_error", runtime.CauseDown},
		"openrouter 429":       {domain.ProviderOpenRouter, `{"error":{"code":429,"message":"slow"}}`, "provider_rate_limited", runtime.CauseDown},
		"openai server":        {domain.ProviderOpenAI, `{"error":{"type":"server_error","code":null,"message":"oops"}}`, "provider_error", runtime.CauseDown},
		"openai quota":         {domain.ProviderOpenAI, `{"error":{"type":"insufficient_quota","code":"insufficient_quota","message":"no credit"}}`, "provider_quota", runtime.CauseLimit},
		"something else":       {domain.ProviderOpenAI, `{"error":{"message":"no"}}`, "provider_error", ""},
	} {
		_, err := chatOver(t, c.kind, "data: "+c.event+"\n\n")
		var e *APIError
		if !errors.As(err, &e) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if cause, _ := e.Cause(); cause != c.cause || e.UserCode() != c.code {
			t.Errorf("%s: %q %q", name, cause, e.UserCode())
		}
	}
}

func TestAnthropicIsAskedToCache(t *testing.T) {
	f := &fakeAPI{t: t}
	f.replies = append(f.replies, f.sse("anthropic_tool_use.sse"), f.sse("anthropic_text.sse"), f.sse("anthropic_text.sse"))
	srv := httptest.NewServer(f)
	defer srv.Close()
	a := &Anthropic{BaseURL: srv.URL, Client: srv.Client()}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: a})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir(), SystemPrompt: "sys"}, &host{})
	if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("x")}); err != nil {
		t.Fatal(err)
	}
	const mark = `"cache_control":{"type":"ephemeral"}`
	for i, b := range f.bodies {
		msgs := b["messages"].([]any)
		if !strings.Contains(mustJSON(b["system"]), mark) || !strings.Contains(mustJSON(msgs[len(msgs)-1]), mark) || !strings.Contains(mustJSON(b["tools"]), mark) || strings.Count(mustJSON(b), mark) != 3 {
			t.Errorf("request %d: %s", i, mustJSON(b))
		}
	}
}

func TestSetModelDropsTheOldEffort(t *testing.T) {
	p := &scripted{replies: []ChatResponse{say("a"), say("b")}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "gpt-5", Options: map[string]string{"effort": "high"}}, RuntimeOptions{Provider: p})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	for _, want := range []string{"gpt-5 high", "gpt-4.1 "} {
		if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("x")}); err != nil {
			t.Fatal(err)
		}
		if got := p.asked[len(p.asked)-1]; got.Model+" "+got.Effort != want {
			t.Errorf("asked %q with effort %q, want %s", got.Model, got.Effort, want)
		}
		if err := r.SetModel(context.Background(), "gpt-4.1", nil); err != nil {
			t.Fatal(err)
		}
	}
}
