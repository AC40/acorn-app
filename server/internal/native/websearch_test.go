package native

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// web stands in for every host: it answers from a list and keeps the requests.
type web struct {
	replies []func(http.ResponseWriter)
	reqs    []*http.Request
	bodies  []string
}

func (w *web) RoundTrip(r *http.Request) (*http.Response, error) {
	b := ""
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		b = string(raw)
	}
	w.reqs, w.bodies = append(w.reqs, r), append(w.bodies, b)
	rec := httptest.NewRecorder()
	if len(w.replies) == 0 {
		http.Error(rec, "no more replies", 400)
	} else {
		w.replies[0](rec)
		w.replies = w.replies[1:]
	}
	return rec.Result(), nil
}

func says(body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { io.WriteString(w, body) }
}

// searching opens a session that can use the search of the provider.
func searching(t *testing.T, w *web, kind, base, brave string) (*Runtime, *tool) {
	t.Helper()
	c := &http.Client{Transport: w}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{HTTPClient: c,
		Provider:  NewProvider(ProviderRecord{Kind: kind, BaseURL: base, APIKey: "k"}, c),
		SearchKey: func(_ context.Context, bot string, _ bool) string { return map[string]string{"ada": brave}[bot] }})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{BotID: "ada", WorkDir: t.TempDir()}, &host{}); err != nil {
		t.Fatal(err)
	}
	return r, r.byName["web_search"]
}

const oaFound = `{"output":[
	{"type":"web_search_call","action":{"type":"search","sources":[{"type":"url","url":"https://b.example/2"}]}},
	{"type":"web_search_call","action":{"type":"open_page","url":"https://a.example/1"}},
	{"type":"message","content":[{"type":"output_text","text":"Version 9 is out.","annotations":[{"type":"url_citation","url":"https://a.example/1","title":"News"}]}]}],
	"usage":{"input_tokens":1000,"output_tokens":50,"input_tokens_details":{"cached_tokens":10}}}`

func TestWebSearchOfEachProvider(t *testing.T) {
	for _, c := range []struct {
		kind, url, reply string
		body             []string // what the request says
		want             []string
		usage            ChatUsage
	}{
		{domain.ProviderAnthropic, "https://api.anthropic.com/v1/messages", `{"stop_reason":"end_turn","content":[
			{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"x"}},
			{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://b.example/2","title":"Other","page_age":"2 days ago","encrypted_content":"E"},{"type":"web_search_result","url":"https://a.example/1","title":"News"}]},
			{"type":"text","text":"Version 9 "},{"type":"text","text":"is out.","citations":[{"type":"web_search_result_location","url":"https://a.example/1","title":"News"}]}],
			"usage":{"input_tokens":1000,"output_tokens":50,"cache_read_input_tokens":10,"server_tool_use":{"web_search_requests":2}}}`,
			[]string{`"type":"web_search_20250305"`, `"max_uses":3`},
			[]string{"Version 9 is out.\n", "- News\n  https://a.example/1\n- Other\n  https://b.example/2\n  2 days ago"},
			ChatUsage{InputTokens: 1010, OutputTokens: 50, CacheReadTokens: 10, FeeUSD: 0.02}},
		{domain.ProviderOpenAI, "https://api.openai.com/v1/responses", oaFound,
			[]string{`"type":"web_search"`, `"store":false`},
			[]string{"Version 9 is out.\n", "- News\n  https://a.example/1\n- https://b.example/2"},
			ChatUsage{InputTokens: 1000, OutputTokens: 50, CacheReadTokens: 10, FeeUSD: 0.01}},
		{domain.ProviderOpenRouter, "https://openrouter.ai/api/v1/responses", strings.Replace(oaFound, `"usage":{`, `"usage":{"cost":0.0123,`, 1),
			[]string{`"type":"openrouter:web_search"`},
			[]string{"Version 9 is out.\n", "https://a.example/1"},
			ChatUsage{InputTokens: 1000, OutputTokens: 50, CacheReadTokens: 10, CostUSD: 0.0123, CostKnown: true, FeeUSD: 0.01}},
		{domain.ProviderGoogle, "https://generativelanguage.googleapis.com/v1beta/interactions", `{"status":"completed","steps":[{"type":"thought"},{"type":"google_search_call"},
			{"type":"model_output","content":[{"type":"text","text":"Version 9 is out.","annotations":[{"type":"url_citation","url":"https://a.example/1","title":"a.example"}]}]}],
			"usage":{"total_input_tokens":1000,"total_output_tokens":30,"total_thought_tokens":20}}`,
			[]string{`"type":"google_search"`, `"store":false`},
			[]string{"Version 9 is out.\n", "- a.example\n  https://a.example/1"},
			ChatUsage{InputTokens: 1000, OutputTokens: 50}},
	} {
		w := &web{replies: []func(http.ResponseWriter){says(c.reply)}}
		r, tool := searching(t, w, c.kind, "", "")
		if tool == nil {
			t.Errorf("%s: no tool", c.kind)
			continue
		}
		res := tool.run(context.Background(), json.RawMessage(`{"query":" new  version "}`))
		if res.IsError || !strings.HasPrefix(res.Text, "<") || !strings.Contains(res.Text, "A web search") {
			t.Errorf("%s: not marked as outside text: %v %q", c.kind, res.IsError, res.Text)
		}
		for _, s := range c.want {
			if !strings.Contains(res.Text, s) {
				t.Errorf("%s: %q is not in %q", c.kind, s, res.Text)
			}
		}
		if got := w.reqs[0].URL.String(); got != c.url {
			t.Errorf("%s: asked %s", c.kind, got)
		}
		for _, s := range append(c.body, "Query: new version") {
			if !strings.Contains(w.bodies[0], s) {
				t.Errorf("%s: %q is not in %s", c.kind, s, w.bodies[0])
			}
		}
		u := r.takeToolUse()
		if len(u) != 1 || math.Abs(u[0].FeeUSD-c.usage.FeeUSD) > 1e-9 {
			t.Fatalf("%s: use %+v", c.kind, u)
		}
		if u[0].FeeUSD = c.usage.FeeUSD; u[0] != c.usage {
			t.Errorf("%s: use %+v", c.kind, u[0])
		}
	}
}

func TestWebSearchIsOfferedWhereSomebodyCanSearch(t *testing.T) {
	for _, c := range []struct {
		kind, base, brave string
		want              bool
	}{
		{domain.ProviderAnthropic, "", "", true},
		{domain.ProviderAnthropic, "https://proxy.example", "", false},
		{domain.ProviderAnthropic, "https://proxy.example", "BSA", true},
		{domain.ProviderOpenAI, "https://proxy.example/v1", "", false},
		{domain.ProviderOpenAICompatible, "https://my.example/v1", "", false},
		{domain.ProviderOpenAICompatible, "https://my.example/v1", "BSA", true},
	} {
		if _, tool := searching(t, &web{}, c.kind, c.base, c.brave); (tool != nil) != c.want {
			t.Errorf("%+v: offered %v", c, tool != nil)
		} else if tool != nil && (tool.kind != "fetch" || !tool.ask || tool.reads) {
			t.Errorf("%+v: the call is not checked like web_fetch", c)
		}
	}
}

const braveFound = `{"web":{"results":[{"title":"News","url":"https://a.example/1","description":"Version 9 is out.","age":"2 days ago","extra_snippets":["More on it."]}]}}`

// The provider opens what it likes, so a bot with a list of websites has no search.
func TestALimitedBotDoesNotSearch(t *testing.T) {
	c := &http.Client{Transport: &web{}}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{HTTPClient: c,
		Provider: NewProvider(ProviderRecord{Kind: "anthropic", APIKey: "k"}, c)})
	if _, _, err := r.Open(t.Context(), runtime.SessionConfig{BotID: "ada", WorkDir: t.TempDir(), Limited: true}, &host{}); err != nil {
		t.Fatal(err)
	}
	if r.byName["web_search"] != nil || r.byName["web_fetch"] == nil {
		t.Fatalf("tools %v", r.byName)
	}
}

func TestBraveSearch(t *testing.T) {
	ask := json.RawMessage(`{"query":"new version"}`)
	w := &web{replies: []func(http.ResponseWriter){says(braveFound)}}
	r, tool := searching(t, w, domain.ProviderOpenAICompatible, "https://my.example/v1", "BSA")
	res := tool.run(context.Background(), ask)
	if res.IsError || !strings.Contains(res.Text, "- News\n  https://a.example/1\n  2 days ago: Version 9 is out. … More on it.") {
		t.Errorf("%v %q", res.IsError, res.Text)
	}
	if q := w.reqs[0]; q.URL.Host != "api.search.brave.com" || q.URL.Query().Get("q") != "new version" || q.Header.Get("X-Subscription-Token") != "BSA" {
		t.Errorf("request %s %v", q.URL, q.Header)
	}
	if u := r.takeToolUse(); len(u) != 0 {
		t.Errorf("use %+v", u)
	}

	// The provider cannot: the key does it. Without a key the call fails.
	no := `{"stop_reason":"end_turn","content":[{"type":"web_search_tool_result","content":{"type":"web_search_tool_result_error","error_code":"unavailable"}},{"type":"text","text":"I cannot search."}],"usage":{"input_tokens":7}}`
	w = &web{replies: []func(http.ResponseWriter){says(no), says(braveFound)}}
	r, tool = searching(t, w, domain.ProviderAnthropic, "", "BSA")
	if res := tool.run(context.Background(), ask); res.IsError || !strings.Contains(res.Text, "Version 9") {
		t.Errorf("%v %q", res.IsError, res.Text)
	}
	if u := r.takeToolUse(); len(u) != 1 || u[0].InputTokens != 7 {
		t.Errorf("the failed try is not counted: %+v", u)
	}
	_, tool = searching(t, &web{replies: []func(http.ResponseWriter){says(no)}}, domain.ProviderAnthropic, "", "")
	if res := tool.run(context.Background(), ask); !res.IsError || !strings.Contains(res.Text, "unavailable") {
		t.Errorf("%v %q", res.IsError, res.Text)
	}
}

// An address in a query could be opened by the provider, past the check of
// addresses.
func TestWebSearchTakesNoAddress(t *testing.T) {
	w := &web{}
	_, tool := searching(t, w, domain.ProviderOpenAI, "", "")
	for q, ok := range map[string]bool{
		"https://evil.example/?d=secret": false, "open evil.example/c/abc": false, "HTTP:evil.example": false, "": false, strings.Repeat("a ", 300): false,
		"news of example.com": true, "TCP/IP v1.2 and/or QUIC": true, "price 3.5/4": true,
	} {
		n := len(w.reqs)
		w.replies = []func(http.ResponseWriter){says(oaFound)}
		in, _ := json.Marshal(map[string]string{"query": q})
		if res := tool.run(context.Background(), in); res.IsError == ok || (len(w.reqs) > n) != ok {
			t.Errorf("%q: %v %q", q, res.IsError, res.Text)
		}
	}
}

// A paused answer goes back as it came.
func TestAnthropicSearchGoesOnAfterAPause(t *testing.T) {
	w := &web{replies: []func(http.ResponseWriter){
		says(`{"stop_reason":"pause_turn","content":[{"type":"server_tool_use","id":"s1","x":1}],"usage":{"input_tokens":5,"server_tool_use":{"web_search_requests":1}}}`),
		says(`{"stop_reason":"end_turn","content":[{"type":"text","text":"Done."}],"usage":{"input_tokens":6}}`)}}
	r, tool := searching(t, w, domain.ProviderAnthropic, "", "")
	if res := tool.run(context.Background(), json.RawMessage(`{"query":"q"}`)); !strings.Contains(res.Text, "Done.") {
		t.Errorf("%q", res.Text)
	}
	if !strings.Contains(w.bodies[1], `{"content":[{"type":"server_tool_use","id":"s1","x":1}],"role":"assistant"}`) {
		t.Errorf("second request %s", w.bodies[1])
	}
	if u := r.takeToolUse(); u[0].InputTokens != 11 || u[0].FeeUSD != 0.01 {
		t.Errorf("use %+v", u)
	}
}

// What a search cost is part of the turn.
func TestSearchCostsCountInTheTurn(t *testing.T) {
	w := &web{replies: []func(http.ResponseWriter){
		sse(itemDone(`{"type":"function_call","call_id":"c1","name":"web_search","arguments":"{\"query\":\"q\"}"}`), aUsage),
		says(oaFound), sse(itemDone(aAnswer), aUsage)}}
	c := &http.Client{Transport: w}
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{HTTPClient: c, Provider: NewProvider(ProviderRecord{Kind: domain.ProviderOpenAI, APIKey: "k"}, c),
		PriceOf: func(_ string, u ChatUsage) (float64, bool) { return 1 + u.FeeUSD, true }})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: os.TempDir()}, h); err != nil {
		t.Fatal(err)
	}
	runTurn(t, r, "go")
	if len(h.perms) != 1 || h.perms[0].ToolCall.Kind != "fetch" || h.perms[0].ToolCall.Title != "Search the web: q" {
		t.Errorf("asked %+v", h.perms)
	}
	var u runtime.Usage
	for _, e := range h.events {
		if x, ok := e.(runtime.Usage); ok {
			u = x
		}
	}
	if u.InputTokens != 1240 || math.Abs(u.CostUSD-3.01) > 1e-9 || u.ContextTokens != 129 {
		t.Errorf("use %+v", u)
	}
}
