package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

func usage(in, out int) ChatResponse {
	r := say("answer")
	r.Usage = ChatUsage{InputTokens: in, OutputTokens: out}
	return r
}

func compactions(h *host) (done, failed int) {
	for _, e := range h.events {
		if c, ok := e.(runtime.Compaction); ok && c.Status == "completed" {
			done++
		} else if ok && c.Status == "failed" {
			failed++
		}
	}
	return done, failed
}

func cachedAnswer(t *testing.T) ChatResponse {
	t.Helper()
	s := &anthropicStream{}
	for _, data := range []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":100,"cache_read_input_tokens":70000,"cache_creation_input_tokens":4000}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"answer"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1000}}`,
	} {
		if _, err := s.handle(data); err != nil {
			t.Fatal(err)
		}
	}
	return s.response()
}

func TestCompactsByTheReportedSize(t *testing.T) {
	const window = 100_000
	words := strings.Repeat("word ", 1000)
	for name, c := range map[string]struct {
		first    ChatResponse
		ask      string
		next     string
		compacts bool
	}{
		"below the limit":                {usage(73_000, 1_000), "hi", "go on", false},
		"the output counts":              {usage(70_000, 5_000), "hi", "go on", true},
		"cached input counts":            {cachedAnswer(t), "hi", "go on", true},
		"what came since counts":         {usage(73_000, 1_000), "hi", words, true},
		"a report beats a guess":         {usage(50_000, 1_000), strings.Repeat(words, 63), "go on", false},
		"without a report it is guessed": {usage(0, 0), strings.Repeat(words, 63), "go on", true},
	} {
		t.Run(name, func(t *testing.T) {
			h, p := &host{}, &scripted{replies: []ChatResponse{c.first, say("SUMMARY"), say("fine")}}
			if !c.compacts {
				p.replies = []ChatResponse{c.first, say("fine")}
			}
			r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, WindowOf: windowOf(window)})
			r.Open(context.Background(), runtime.SessionConfig{}, h)
			runTurn(t, r, c.ask)
			runTurn(t, r, c.next)
			if done, failed := compactions(h); done != map[bool]int{true: 1}[c.compacts] || failed != 0 {
				t.Errorf("%d compactions, %d failed", done, failed)
			}
			if c.compacts && r.contextSize(r.messages()) > 10_000 && c.first.Usage.InputTokens > 0 {
				t.Errorf("the size after the compaction is still %d", r.contextSize(r.messages()))
			}
		})
	}
}

func TestCompactsNoLaterThanTheMost(t *testing.T) {
	for name, c := range map[string]struct {
		kind          string
		window, cheap int
		want          int
	}{
		"a small window":          {domain.ProviderAnthropic, 200_000, 0, 150_000},
		"a large window":          {domain.ProviderAnthropic, 1_000_000, 0, 370_000},
		"OpenAI's price limit":    {domain.ProviderOpenAI, 1_000_000, 272_000, 204_000},
		"a price limit elsewhere": {domain.ProviderGoogle, 1_000_000, 200_000, 370_000},
	} {
		t.Run(name, func(t *testing.T) {
			for size, compacts := range map[int]int{c.want - 1000: 0, c.want: 1} {
				h := &host{}
				p := &scripted{replies: []ChatResponse{usage(size, 0), say("SUMMARY"), say("fine")}}
				r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, ProviderKind: c.kind,
					WindowOf: windowOf(c.window), CheapBelow: func(string) int { return c.cheap }})
				r.Open(context.Background(), runtime.SessionConfig{}, h)
				for i := range 40 {
					r.history = append(r.history, userText(fmt.Sprint("question ", i, strings.Repeat(" word", c.want/80))), say("ok").Message)
				}
				runTurn(t, r, "hi")
				runTurn(t, r, "go on")
				if done, _ := compactions(h); done != compacts {
					t.Fatalf("%d compactions at %d tokens", done, size)
				}
				if kept := estimateTokens("", nil, r.history); compacts == 1 && kept > c.want/3+1000 {
					t.Errorf("kept %d tokens of %d", kept, c.want)
				}
			}
		})
	}
}

type strictAPI struct {
	limit   int
	status  int
	refusal string
	always  bool
	noSum   bool
	calls   []string
	bodies  []string
}

func (s *strictAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body, kind := string(raw), "turn"
	if strings.Contains(body, "getting long") {
		kind = "summary"
	}
	s.calls, s.bodies = append(s.calls, kind), append(s.bodies, body)
	if len(body)/4 > s.limit || s.always && kind == "turn" || s.noSum && kind == "summary" {
		if s.status == http.StatusOK {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", s.refusal)
			return
		}
		w.WriteHeader(s.status)
		io.WriteString(w, s.refusal)
		return
	}
	text := map[string]string{"turn": "answer", "summary": "SUMMARY"}[kind]
	switch {
	case strings.HasSuffix(r.URL.Path, "/messages"):
		textAnswer(text)(w, nil)
	case strings.HasSuffix(r.URL.Path, "/responses"):
		fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\ndata: {\"type\":\"response.completed\",\"response\":{}}\n\n", text)
	default:
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", text)
	}
}

func (s *strictAPI) talk(t *testing.T, kind string, history []Message) (*host, *Runtime, runtime.TurnResult, error) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	var p Provider = &OpenAICompat{Kind: kind, BaseURL: srv.URL, Client: srv.Client()}
	switch kind {
	case domain.ProviderAnthropic:
		p = &Anthropic{BaseURL: srv.URL, Client: srv.Client()}
	case domain.ProviderOpenAI:
		p = &OpenAI{OpenAICompat: OpenAICompat{Kind: kind, BaseURL: srv.URL, Client: srv.Client()}}
	}
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, ProviderKind: kind, WindowOf: windowOf(200_000)})
	r.Open(context.Background(), runtime.SessionConfig{}, h)
	r.history = history
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("THE QUESTION")})
	return h, r, res, err
}

func longTalk() []Message {
	var msgs []Message
	for i := range 30 {
		msgs = append(msgs, userText(fmt.Sprintf("question %d", i)), say(strings.Repeat("a long answer ", 200)).Message)
	}
	return msgs
}

const (
	anthropicTooLong  = `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 215400 tokens > 200000 maximum"}}`
	anthropicNoRoom   = "{\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"input length and `max_tokens` exceed context limit: 198157 + 21333 > 200000, decrease input length or `max_tokens` and try again\"}}"
	responsesTooLong  = `{"error":{"message":"Your input exceeds the context window of this model. Please adjust your input and try again.","type":"invalid_request_error","param":"input","code":"context_length_exceeded"}}`
	responsesFailed   = `{"type":"response.failed","response":{"error":{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model. Please adjust your input and try again."}}}`
	completionTooLong = `{"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 142310 tokens.","type":"invalid_request_error","param":"messages","code":"context_length_exceeded"}}`
	googleTooLong     = `[{"error":{"code":400,"message":"The input token count (35868) exceeds the maximum number of tokens allowed (32768).","status":"INVALID_ARGUMENT"}}]`
	openRouterTooLong = `{"error":{"message":"This endpoint's maximum context length is 8192 tokens. However, you requested about 12490 tokens (490 of text input, 12000 in the output). Please reduce the length of either one, or use the \"middle-out\" transform to compress your prompt automatically.","code":400}}`
	openRouterTyped   = `{"error":{"message":"Provider returned error","code":400,"metadata":{"error_type":"context_length_exceeded"}}}`
)

func TestTooLongIsCompactedAndSentAgainOnce(t *testing.T) {
	for name, c := range map[string]struct {
		kind   string
		status int
		body   string
	}{
		"Anthropic":                      {domain.ProviderAnthropic, 400, anthropicTooLong},
		"Anthropic, older models":        {domain.ProviderAnthropic, 400, anthropicNoRoom},
		"OpenAI Responses":               {domain.ProviderOpenAI, 400, responsesTooLong},
		"OpenAI Responses in the stream": {domain.ProviderOpenAI, 200, responsesFailed},
		"OpenAI chat completions":        {domain.ProviderOpenAICompatible, 400, completionTooLong},
		"Google":                         {domain.ProviderGoogle, 400, googleTooLong},
		"OpenRouter":                     {domain.ProviderOpenRouter, 400, openRouterTooLong},
		"OpenRouter with a type":         {domain.ProviderOpenRouter, 400, openRouterTyped},
	} {
		t.Run(name, func(t *testing.T) {
			api := &strictAPI{limit: 15_000, status: c.status, refusal: c.body}
			h, r, res, err := api.talk(t, c.kind, longTalk())
			if err != nil || res.FinalText != "answer" || !slices.Equal(api.calls, []string{"turn", "summary", "turn"}) {
				t.Fatalf("%+v %v after %v", res, err, api.calls)
			}
			if done, failed := compactions(h); done != 1 || failed != 0 {
				t.Errorf("%d compactions, %d failed", done, failed)
			}
			if last := api.bodies[2]; !strings.Contains(last, "SUMMARY") || !strings.Contains(last, "THE QUESTION") || strings.Contains(last, "question 0") {
				t.Errorf("sent again: %.300s", last)
			}
			if !strings.Contains(api.bodies[1], "question 0") || !strings.Contains(api.bodies[1], "THE QUESTION") {
				t.Error("the summary does not cover the whole talk")
			}
			if len(r.history) == 0 || !isSummary(r.history[0]) {
				t.Error("the history still has the old messages")
			}
		})
	}
}

func TestOtherRefusalsAreNotCompacted(t *testing.T) {
	for name, c := range map[string]struct {
		kind   string
		status int
		body   string
	}{
		"Anthropic, max_tokens too large":     {domain.ProviderAnthropic, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 64001 > 64000, which is the maximum allowed number of output tokens for claude-sonnet-4-5"}}`},
		"Anthropic, a bad request":            {domain.ProviderAnthropic, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"This model does not support assistant message prefill. The conversation must end with a user message."}}`},
		"Anthropic, too many bytes":           {domain.ProviderAnthropic, 413, `{"type":"error","error":{"type":"request_too_large","message":"Request exceeds the maximum allowed number of bytes."}}`},
		"Anthropic, input tokens per minute":  {domain.ProviderAnthropic, 429, `{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your organization's rate limit of 30,000 input tokens per minute."}}`},
		"OpenAI, max_tokens too large":        {domain.ProviderOpenAICompatible, 400, `{"error":{"message":"max_tokens is too large: 20000. This model supports at most 16384 completion tokens, whereas you provided 20000.","type":"invalid_request_error","param":"max_tokens","code":"invalid_value"}}`},
		"OpenAI, tokens per minute":           {domain.ProviderOpenAICompatible, 429, `{"error":{"message":"Request too large for gpt-5 on tokens per min (TPM): Limit 30000, Requested 40000. The input or output tokens must be reduced in order to run successfully.","type":"tokens","code":"rate_limit_exceeded"}}`},
		"OpenAI, quota":                       {domain.ProviderOpenAICompatible, 429, `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"insufficient_quota","code":"insufficient_quota"}}`},
		"OpenRouter, its own cap on tokens":   {domain.ProviderOpenRouter, 400, `{"error":{"message":"Token budget exceeded","code":400,"metadata":{"error_type":"token_limit_exceeded"}}}`},
		"OpenRouter, one string is too long":  {domain.ProviderOpenRouter, 400, `{"error":{"message":"String too long","code":400,"metadata":{"error_type":"string_too_long"}}}`},
		"Google, a request that is not valid": {domain.ProviderGoogle, 400, `[{"error":{"code":400,"message":"Request contains an invalid argument.","status":"INVALID_ARGUMENT"}}]`},
	} {
		t.Run(name, func(t *testing.T) {
			api := &strictAPI{limit: 15_000, status: c.status, refusal: c.body}
			h, r, _, err := api.talk(t, c.kind, longTalk())
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != c.status {
				t.Fatalf("the user sees %v", err)
			}
			if done, failed := compactions(h); done+failed != 0 || slices.Contains(api.calls, "summary") || len(r.history) != 61 {
				t.Errorf("compacted after %v", api.calls)
			}
		})
	}
}

func TestTooLongTwiceShowsTheError(t *testing.T) {
	for name, c := range map[string]struct {
		api   strictAPI
		calls []string
	}{
		"the second try fails": {strictAPI{limit: 15_000, always: true}, []string{"turn", "summary", "turn"}},
		"the summary fails":    {strictAPI{limit: 15_000, noSum: true}, []string{"turn", "summary"}},
	} {
		t.Run(name, func(t *testing.T) {
			api := &c.api
			api.status, api.refusal = 400, anthropicTooLong
			_, _, _, err := api.talk(t, domain.ProviderAnthropic, longTalk())
			if err == nil || !strings.Contains(err.Error(), "prompt is too long") || !slices.Equal(api.calls, c.calls) {
				t.Errorf("%v after %v", err, api.calls)
			}
		})
	}
}

func TestTheSummaryOfATooLongTalkFits(t *testing.T) {
	code := mustJSON(map[string]string{"path": "a.go", "content": strings.Repeat("x := 1\n", 1200)})
	use := func(id string) Message {
		return Message{Role: "assistant", Parts: []Part{{Type: "tool_use", ToolID: id, ToolName: "write_file", Input: json.RawMessage(code)}}}
	}
	result := func(id, text string) Message {
		return Message{Role: "user", Parts: []Part{{Type: "tool_result", ToolID: id, Text: text}}}
	}
	for name, step := range map[string]func(i int) []Message{
		"files it wrote":   func(i int) []Message { return []Message{use(fmt.Sprint(i)), result(fmt.Sprint(i), "saved")} },
		"files it read":    func(i int) []Message { return []Message{use(fmt.Sprint(i)), result(fmt.Sprint(i), code)} },
		"messages of both": func(i int) []Message { return []Message{say(code).Message, userText(code)} },
	} {
		t.Run(name, func(t *testing.T) {
			history := []Message{userText("write the files")}
			for i := range 20 {
				history = append(history, step(i)...)
			}
			history = append(history, say("done").Message)
			api := &strictAPI{limit: estimateTokens("", nil, history) * 7 / 10, status: 400, refusal: anthropicTooLong}
			_, _, res, err := api.talk(t, domain.ProviderAnthropic, history)
			if err != nil || res.FinalText != "answer" || !slices.Equal(api.calls, []string{"turn", "summary", "turn"}) {
				t.Errorf("%+v %v after %v", res, err, api.calls)
			}
		})
	}
}

func TestAnAnswerThatFillsTheWindowCountsAsCutOff(t *testing.T) {
	s := &anthropicStream{stop: "model_context_window_exceeded"}
	if got := s.response().StopReason; got != "max_tokens" {
		t.Errorf("%q", got)
	}
}

func TestOlderMissingStaysInTheSummary(t *testing.T) {
	for name, c := range map[string]struct {
		handoff *runtime.Handoff
		want    int
	}{
		"missing now":           {&runtime.Handoff{Summary: "old", Missing: true}, 1},
		"missing since earlier": {&runtime.Handoff{Summary: "old " + runtime.OlderMissing, Missing: true}, 1},
		"nothing missing":       {&runtime.Handoff{Summary: "old"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			p := &scripted{replies: []ChatResponse{say("answer"), say("SUMMARY")}}
			r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p})
			r.Open(context.Background(), runtime.SessionConfig{}, &host{})
			if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("hi"), Handoff: c.handoff}); err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(p.seen[0][0].TextOf(), runtime.OlderMissing); n != c.want {
				t.Errorf("the handover says it %d times", n)
			}
			s, err := r.Summarize(context.Background(), "sum up")
			if n := strings.Count(s, runtime.OlderMissing); err != nil || n != c.want {
				t.Errorf("the summary says it %d times: %q %v", n, s, err)
			}
		})
	}
}

func TestTheConversationCountsToolResultsButNotTheSetup(t *testing.T) {
	setup := runtime.SessionConfig{SystemPrompt: strings.Repeat("a rule ", 20_000)}
	output := strings.Repeat("12345 ", maxToolOutput/6)
	for name, c := range map[string]struct {
		history    []Message
		usage      ChatResponse
		more, less int
	}{
		"a greeting":                      {nil, usage(40_000, 10), 0, 100},
		"three large results, guessed":    {[]Message{userText("look"), toolResults(output), toolResults(output), toolResults(output)}, usage(0, 0), 22_000, 23_000},
		"three large results, as counted": {[]Message{userText("look"), toolResults(output), toolResults(output), toolResults(output)}, usage(80_000, 0), 30_000, 32_000},
	} {
		t.Run(name, func(t *testing.T) {
			r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: &scripted{replies: []ChatResponse{c.usage}}, WindowOf: windowOf(1_000_000)})
			r.Open(context.Background(), setup, &host{})
			r.history = c.history
			runTurn(t, r, "hi")
			if n := r.ConversationTokens(); n < c.more || n > c.less {
				t.Errorf("%d tokens", n)
			}
		})
	}
}
