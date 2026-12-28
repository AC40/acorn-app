package native

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

type gateway struct {
	fakeAPI
	paths []string
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.paths = append(g.paths, r.Method+" "+r.URL.Path)
	g.mu.Unlock()
	g.fakeAPI.ServeHTTP(w, r)
}

func anthropicEndpoint(t *testing.T, key string, replies ...string) (*gateway, *Anthropic) {
	t.Helper()
	g := &gateway{fakeAPI: fakeAPI{t: t}}
	for _, name := range replies {
		g.replies = append(g.replies, g.sse(name))
	}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	p := NewProvider(ProviderRecord{Kind: domain.ProviderAnthropicCompatible, BaseURL: srv.URL + "/api/anthropic", APIKey: key}, srv.Client())
	return g, p.(*Anthropic)
}

func TestAnAnthropicCompatibleEndpointRunsATurnWithATool(t *testing.T) {
	g, endpoint := anthropicEndpoint(t, "gw-key-1", "anthropic_gateway_tool_use.sse", "anthropic_gateway_text.sse")
	work, h := t.TempDir(), &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Provider: "my-gateway", Model: "glm-4.6", Options: map[string]string{"effort": "high"}},
		RuntimeOptions{Provider: endpoint, ProviderKind: domain.ProviderAnthropicCompatible})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{BotID: "b", WorkDir: work, SystemPrompt: "You are Pip."}, h); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{
		{Type: "text", Text: "make the file in the picture"}, {Type: "image", MimeType: "image/png", Data: "aGVsbG8="}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != "end_turn" || res.FinalText != "Done: the file says acorn-42." {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a.txt")); strings.TrimSpace(string(b)) != "acorn-42" {
		t.Errorf("the tool of the first answer did not run: a.txt = %q", b)
	}

	if want := []string{"POST /api/anthropic/v1/messages", "POST /api/anthropic/v1/messages"}; !slices.Equal(g.paths, want) {
		t.Errorf("asked %q, want %q", g.paths, want)
	}
	for name, want := range map[string]string{"x-api-key": "gw-key-1", "Authorization": "Bearer gw-key-1", "anthropic-version": "2023-06-01", "Accept": "text/event-stream"} {
		if got := g.headers[0].Get(name); got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}
	first := g.bodies[0]
	if first["model"] != "glm-4.6" || first["stream"] != true || first["max_tokens"] != float64(32000) {
		t.Errorf("model, stream, max_tokens: %v %v %v", first["model"], first["stream"], first["max_tokens"])
	}
	if first["thinking"] != nil || first["output_config"] != nil {
		t.Errorf("a model that is not Claude was asked for Claude's thinking: %v %v", first["thinking"], first["output_config"])
	}
	if system := mustJSON(first["system"]); !strings.Contains(system, `"text":"You are Pip.`) || !strings.Contains(system, `"cache_control":{"type":"ephemeral"}`) {
		t.Errorf("system: %s", system)
	}
	tools := first["tools"].([]any)
	if tool := tools[0].(map[string]any); tool["name"] == "" || tool["description"] == "" || tool["input_schema"] == nil {
		t.Errorf("tool: %v", tool)
	}
	if asked := mustJSON(first["messages"]); !strings.Contains(asked, `"source":{"data":"aGVsbG8=","media_type":"image/png","type":"base64"},"type":"image"}`) ||
		!strings.Contains(asked, `{"text":"make the file in the picture","type":"text"}`) {
		t.Errorf("the first request: %s", asked)
	}

	second := mustJSON(g.bodies[1]["messages"])
	for _, want := range []string{
		`{"thinking":"A file is wanted.","type":"thinking"}`,
		`{"text":"On it.","type":"text"}`,
		`{"id":"call_gw_7","input":{"command":"echo acorn-$((6*7)) \u003e a.txt \u0026\u0026 cat a.txt"},"name":"bash","type":"tool_use"}`,
		`"content":"acorn-42\n","tool_use_id":"call_gw_7","type":"tool_result"}`,
	} {
		if !strings.Contains(second, want) {
			t.Errorf("the second request misses %s: %s", want, second)
		}
	}

	if h.text("thought") != "A file is wanted." || h.text("message") != "it.Done: the file says acorn-42." {
		t.Errorf("shown while it came: %q / %q", h.text("thought"), h.text("message"))
	}
	var usage runtime.Usage
	for _, e := range h.events {
		if u, ok := e.(runtime.Usage); ok {
			usage = u
		}
	}
	if usage.InputTokensWithCache != 840+700 || usage.CacheReadTokens != 200 || usage.OutputTokens != 31+12 {
		t.Errorf("usage %+v", usage)
	}
}

func TestClaudeBehindAnAnthropicCompatibleEndpointThinks(t *testing.T) {
	g, endpoint := anthropicEndpoint(t, "", "anthropic_text.sse")
	if _, err := endpoint.Chat(context.Background(), ChatRequest{Model: "claude-opus-5-6", Effort: "low", Messages: []Message{userText("hi")}}, nil); err != nil {
		t.Fatal(err)
	}
	thinking, _ := g.bodies[0]["thinking"].(map[string]any)
	output, _ := g.bodies[0]["output_config"].(map[string]any)
	if thinking["type"] != "adaptive" || output["effort"] != "low" {
		t.Errorf("thinking %v, output_config %v", thinking, output)
	}
	if h := g.headers[0]; h.Get("x-api-key") != "" || h.Get("Authorization") != "" {
		t.Errorf("an endpoint without a key was sent one: %v", h)
	}
}

func TestTheBaseURLOfAnAnthropicCompatibleEndpointMayNameThePath(t *testing.T) {
	for typed, want := range map[string]string{
		"https://gw.example/api/anthropic":     "https://gw.example/api/anthropic",
		"https://gw.example/v1":                "https://gw.example",
		"https://gw.example/v1/":               "https://gw.example",
		"https://gw.example/v1/messages":       "https://gw.example",
		"https://gw.example/anthropic/v1/":     "https://gw.example/anthropic",
		"http://localhost:4000":                "http://localhost:4000",
		"https://gw.example/team/v1/messages/": "https://gw.example/team",
	} {
		a := &Anthropic{Kind: domain.ProviderAnthropicCompatible, BaseURL: typed}
		if got := a.base(); got != want {
			t.Errorf("%s is asked at %s, want %s", typed, got, want)
		}
	}
	if own := (&Anthropic{BaseURL: "https://proxy.example/v1"}).base(); own != "https://proxy.example/v1" {
		t.Errorf("the address of the Anthropic key changed: %s", own)
	}
}

func TestAnAnthropicCompatibleEndpointSaysWhatIsWrong(t *testing.T) {
	for name, c := range map[string]struct {
		status           int
		body, code, hint string
		cause            string
	}{
		"a wrong key":             {401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "provider_auth", "check the key", runtime.CauseKey},
		"a key without the right": {403, `{"type":"error","error":{"type":"permission_error","message":"no access to this model"}}`, "provider_auth", "check the key", runtime.CauseKey},
		"an unknown model":        {404, `{"type":"error","error":{"type":"not_found_error","message":"model: glm-9"}}`, "provider_model_not_found", "Pick another model", runtime.CauseModel},
		"no credit":               {402, `{"type":"error","error":{"type":"billing_error","message":"balance too low"}}`, "provider_quota", "Add credit", runtime.CauseLimit},
		"too fast":                {429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, "provider_rate_limited", "Wait a bit", runtime.CauseDown},
		"a bad request":           {400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: too large"}}`, "provider_error", "Try again", ""},
		"an error like OpenAI's":  {401, `{"error":{"message":"Incorrect API key","type":"invalid_api_key","code":"invalid_api_key"}}`, "provider_auth", "check the key", runtime.CauseKey},
		"an error as plain text":  {404, `{"detail":"Not Found"}`, "provider_model_not_found", "Pick another model", runtime.CauseModel},
	} {
		g, endpoint := anthropicEndpoint(t, "k")
		refuse := func(w http.ResponseWriter, _ map[string]any) {
			w.WriteHeader(c.status)
			io.WriteString(w, c.body)
		}
		g.replies = append(g.replies, refuse, refuse, refuse)
		_, err := endpoint.Chat(context.Background(), ChatRequest{Model: "glm-9", Messages: []Message{userText("hi")}}, nil)
		var e *APIError
		if !errors.As(err, &e) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if cause, _ := e.Cause(); e.UserCode() != c.code || cause != c.cause || !strings.Contains(e.UserHint(), c.hint) || e.UserMessage() == "" {
			t.Errorf("%s: code %q, cause %q, hint %q", name, e.UserCode(), cause, e.UserHint())
		}
	}

	g, endpoint := anthropicEndpoint(t, "k")
	busy := func(w http.ResponseWriter, _ map[string]any) {
		w.WriteHeader(529)
		io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
	}
	g.replies = append(g.replies, busy, busy, g.sse("anthropic_gateway_text.sse"))
	resp, err := endpoint.Chat(context.Background(), ChatRequest{Model: "glm-4.6", Messages: []Message{userText("hi")}}, nil)
	if err != nil || resp.Message.TextOf() != "Done: the file says acorn-42." || resp.StopReason != "end_turn" || len(g.bodies) != 3 {
		t.Errorf("a busy endpoint is asked again: %q %v after %d requests", resp.Message.TextOf(), err, len(g.bodies))
	}
}

func ownEndpoints(t *testing.T, serve http.HandlerFunc) (*ProviderService, string) {
	t.Helper()
	srv := httptest.NewServer(serve)
	t.Cleanup(srv.Close)
	return NewProviderService(memoryKeys{}, ServiceOptions{HTTPClient: srv.Client(), CheckVoice: func(context.Context, ProviderRecord) error { return nil }}), srv.URL
}

func TestAnAnthropicCompatibleEndpointListsItsModels(t *testing.T) {
	var asked []string
	s, url := ownEndpoints(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("x-api-key")+" "+r.Header.Get("Authorization")+" "+r.Header.Get("anthropic-version"))
		if r.URL.Query().Get("after_id") == "" {
			io.WriteString(w, `{"data":[{"type":"model","id":"claude-opus-5-6","display_name":"Claude Opus 5.6","max_input_tokens":1000000},{"id":"glm-4.6","name":"GLM 4.6","context_length":200000}],"has_more":true,"last_id":"glm-4.6"}`)
			return
		}
		io.WriteString(w, `{"data":[{"id":"kimi-k2"}],"has_more":false,"last_id":"kimi-k2"}`)
	})
	kind, key, base := domain.ProviderAnthropicCompatible, "gw-key-1", url+"/v1"
	info, err := s.Put(t.Context(), "my-gateway", domain.ProviderInput{Kind: &kind, APIKey: &key, BaseURL: &base})
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != domain.ProviderAnthropicCompatible || !info.Configured || info.NoModelList || info.LastError != nil || len(info.TypedModels) != 0 {
		t.Fatalf("%+v", info)
	}
	var got []string
	for _, m := range info.Models {
		got = append(got, fmt.Sprintf("%s|%s|%d|%d", m.ID, m.Name, domain.Deref(m.ContextWindow), len(m.Options)))
	}
	if want := []string{"claude-opus-5-6|Claude Opus 5.6|1000000|1", "glm-4.6|GLM 4.6|200000|0", "kimi-k2|kimi-k2|0|0"}; !slices.Equal(got, want) {
		t.Errorf("models %q, want %q", got, want)
	}
	if want := []string{"GET /v1/models?limit=1000 gw-key-1 Bearer gw-key-1 2023-06-01", "GET /v1/models?limit=1000&after_id=glm-4.6 gw-key-1 Bearer gw-key-1 2023-06-01"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	rt, err := s.Factory().New(runtime.Brain{Kind: runtime.BrainAPI, Provider: "my-gateway", Model: "glm-4.6"})
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := rt.(*Runtime).opts.Provider.(*Anthropic); !ok || a.Kind != domain.ProviderAnthropicCompatible || rt.(*Runtime).window() != 200000 {
		t.Errorf("the brain of a bot on it: %+v with a window of %d", rt.(*Runtime).opts.Provider, rt.(*Runtime).window())
	}
}

func TestAnEndpointWithoutAModelListTakesTypedModels(t *testing.T) {
	for _, kind := range []string{domain.ProviderAnthropicCompatible, domain.ProviderOpenAICompatible} {
		var asked []string
		keyIsGood := true
		s, url := ownEndpoints(t, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			asked = append(asked, r.Method+" "+r.URL.Path)
			switch {
			case r.Method == "GET":
				http.NotFound(w, r)
			case !keyIsGood:
				w.WriteHeader(401)
				io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			case !strings.Contains(string(body), `"model":"glm-4.6"`):
				t.Errorf("%s: the try asked for another model: %s", kind, body)
			case kind == domain.ProviderAnthropicCompatible:
				textAnswer("Hello")(w, nil)
			default:
				io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}
		})
		ctx, base := t.Context(), url
		info, err := s.Put(ctx, "my-gateway", domain.ProviderInput{Kind: &kind, BaseURL: &base})
		if err != nil {
			t.Fatal(err)
		}
		if !info.NoModelList || !info.Configured || len(info.Models) != 0 || info.LastError == nil ||
			*info.LastError != "The endpoint did not list its models (HTTP 404). Check the URL, or type the model ids." {
			t.Fatalf("%s without a list: %+v %q", kind, info, domain.Deref(info.LastError))
		}

		typed := []string{" glm-4.6 ", "claude-sonnet-5-6", "", "glm-4.6"}
		info, err = s.Put(ctx, "my-gateway", domain.ProviderInput{Models: &typed})
		if err != nil {
			t.Fatal(err)
		}
		if !info.NoModelList || info.LastError != nil || !slices.Equal(info.TypedModels, []string{"glm-4.6", "claude-sonnet-5-6"}) || len(info.Models) != 2 || info.Models[0].ID != "glm-4.6" {
			t.Fatalf("%s with typed models: %+v %q", kind, info, domain.Deref(info.LastError))
		}
		if effort := len(info.Models[1].Options) == 1; effort != (kind == domain.ProviderAnthropicCompatible) {
			t.Errorf("%s: effort for a typed Claude model is %v", kind, effort)
		}
		if tried := asked[len(asked)-1]; !strings.HasPrefix(tried, "POST ") {
			t.Errorf("%s: the first typed model was not tried: %q", kind, asked)
		}

		keyIsGood = false
		key := "a-wrong-key"
		info, err = s.Put(ctx, "my-gateway", domain.ProviderInput{APIKey: &key})
		if err != nil {
			t.Fatal(err)
		}
		if info.LastError == nil || !strings.HasPrefix(*info.LastError, "The provider rejected the API key") || len(info.Models) != 2 {
			t.Errorf("%s with a wrong key: %+v %q", kind, info, domain.Deref(info.LastError))
		}

		before := len(asked)
		if _, err := s.askModels(ctx, "my-gateway", trustTypedModels); err != nil {
			t.Fatal(err)
		}
		info, _ = s.Get(ctx, "my-gateway")
		if len(asked) != before+1 || !strings.HasPrefix(asked[before], "GET ") || info.LastError == nil || len(info.Models) != 2 {
			t.Errorf("%s: a look at the list costs no message and keeps what the try found: %q %+v", kind, asked[before:], info)
		}
	}
}

func TestTheFormatOfAnEndpointIsAChoiceOfTwo(t *testing.T) {
	s, url := ownEndpoints(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[{"id":"m1"}]}`)
	})
	ctx, base := t.Context(), url
	openai, anthropic, google := domain.ProviderOpenAICompatible, domain.ProviderAnthropicCompatible, domain.ProviderGoogle
	if info, err := s.Put(ctx, "mine", domain.ProviderInput{BaseURL: &base}); err != nil || info.Kind != openai {
		t.Fatalf("an endpoint without a format: %+v %v", info, err)
	}
	if info, err := s.Put(ctx, "mine", domain.ProviderInput{Kind: &anthropic}); err != nil || info.Kind != anthropic || len(info.Models) != 1 {
		t.Fatalf("the other format: %+v %v", info, err)
	}
	if info, err := s.Put(ctx, "mine", domain.ProviderInput{Name: &base}); err != nil || info.Kind != anthropic {
		t.Fatalf("a change without a format: %+v %v", info, err)
	}
	spaced, many := []string{"glm 4.6"}, make([]string, maxTypedModels+1)
	for i := range many {
		many[i] = fmt.Sprint("m", i)
	}
	key := "sk-ant-" + "api03-abcdefgh1234"
	for name, c := range map[string]struct {
		id   string
		in   domain.ProviderInput
		code string
	}{
		"a format that is no endpoint":    {"mine", domain.ProviderInput{Kind: &google}, "invalid_provider_kind"},
		"another format for Anthropic":    {domain.ProviderAnthropic, domain.ProviderInput{APIKey: &key, Kind: &anthropic}, "invalid_provider_kind"},
		"typed models for Anthropic":      {domain.ProviderAnthropic, domain.ProviderInput{APIKey: &key, Models: &spaced}, "models_not_typed"},
		"a model id with a space":         {"mine", domain.ProviderInput{Models: &spaced}, "invalid_model_id"},
		"more model ids than the limit":   {"mine", domain.ProviderInput{Models: &many}, "too_many_models"},
		"the other format and no address": {"second", domain.ProviderInput{Kind: &anthropic}, "base_url_required"},
	} {
		var p *runtime.Problem
		if _, err := s.Put(ctx, c.id, c.in); !errors.As(err, &p) || p.Code != c.code || p.Status != 400 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if list, _ := s.List(ctx); len(list) != 7 || list[6].ID != "mine" {
		t.Errorf("a refused change left something behind: %+v", list)
	}
}
