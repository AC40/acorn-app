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

func toolResults(text string) Message {
	return Message{Role: "user", Parts: []Part{{Type: "tool_result", ToolID: "x", Text: text}}}
}

func TestSplitForCompaction(t *testing.T) {
	msgs := []Message{userText(strings.Repeat("a", 4000)), say("ok").Message, userText("q2"), say("use tool").Message,
		toolResults(strings.Repeat("r", 400)), say("done").Message, userText("q3")}
	for keep, want := range map[int]int{
		100000: 2, // the first message always goes: else nothing gets shorter
		200:    2,
		100:    6, // the tool result has no room, and a tail starts with the user
		1:      6, // the last message of the user stays, however long it is
	} {
		if got := splitForCompaction(msgs, keep); got != want {
			t.Errorf("keep %d: cut at %d, want %d", keep, got, want)
		}
	}
	one := []Message{userText("q"), say("tool").Message, toolResults("r"), say("tool").Message, toolResults("r")}
	if got := splitForCompaction(one, 1000); got != len(one) {
		t.Errorf("one long turn: cut at %d", got)
	}
}

// small is a model that refuses what does not fit in its window, as the real
// ones do.
type small struct {
	window    int
	summaries int
	seen      [][]Message
}

func (s *small) Chat(_ context.Context, req ChatRequest, _ func(StreamEvent)) (ChatResponse, error) {
	if n := estimateTokens(req.System, req.Tools, req.Messages); n > s.window {
		return ChatResponse{}, &APIError{Status: 400, Message: fmt.Sprintf("prompt is too long: %d tokens", n)}
	}
	s.seen = append(s.seen, req.Messages)
	if strings.Contains(mustJSON(req.Messages), "getting long") {
		s.summaries++
		return say("SUMMARY"), nil
	}
	return say("answer"), nil
}

func (s *small) Models(context.Context) ([]domain.ModelInfo, error) { return nil, nil }

// A history that has grown over the window is made to fit again: the summary
// is asked for with shorter tool results.
func TestAHistoryOverTheWindowRecovers(t *testing.T) {
	const window = 20000
	p := &small{window: window}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p, WindowOf: windowOf(window)})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &host{})
	r.history = []Message{userText("read the logs")}
	for range 5 {
		r.history = append(r.history, say("next").Message, toolResults("log "+strings.Repeat("x", maxToolOutput)))
	}
	r.history = append(r.history, userText(strings.Repeat("a long paste ", 8000)), say("read").Message)
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: steerText("go on")})
	if err != nil || res.FinalText != "answer" || p.summaries != 1 {
		t.Fatalf("%+v %v after %d summaries", res, err, p.summaries)
	}
	if asked := mustJSON(p.seen[0]); !strings.Contains(asked, "read the logs") || !strings.Contains(asked, "log xxx") {
		t.Error("the summary was asked for without what there is to sum up")
	}
}

// One turn with many tool calls can fill the window: it is made shorter
// inside the turn, and tool calls stay with their results.
func TestCompactionInsideATurn(t *testing.T) {
	big := strings.Repeat("word ", 900)
	step, compactions := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "getting long") {
			compactions++
			textAnswer("SUMMARY")(w, nil)
			return
		}
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		json.Unmarshal(raw, &body)
		if len(body.Messages) == 0 || body.Messages[0].Role != "user" || strings.Contains(string(body.Messages[0].Content), `"tool_result"`) {
			t.Errorf("the history starts with %s", raw[:min(len(raw), 300)])
		}
		for i := 1; i < len(body.Messages); i++ {
			if body.Messages[i].Role == body.Messages[i-1].Role {
				t.Errorf("two messages of the %s in a row", body.Messages[i].Role)
			}
		}
		if step++; step > 6 {
			textAnswer("done")(w, nil)
			return
		}
		toolReply(fmt.Sprint("t", step), "read_file", `{"path":"big.txt"}`, "tool_use")(w, nil)
	}))
	defer srv.Close()
	work := t.TempDir()
	os.WriteFile(filepath.Join(work, "big.txt"), []byte(big), 0o644)
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}, WindowOf: windowOf(6000)})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: work}, &host{})
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "THE TASK"}}})
	if err != nil || res.FinalText != "done" {
		t.Fatalf("%+v %v", res, err)
	}
	if compactions == 0 {
		t.Fatal("never compacted")
	}
	if first := r.history[0].TextOf(); !strings.Contains(first, "SUMMARY") || !strings.Contains(first, "THE TASK") {
		t.Errorf("the summary lost the task: %q", first)
	}
}

func TestCompactionAndSummarize(t *testing.T) {
	// Answer by content: summary requests get a summary, others an answer.
	var compactions, summaries int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(raw), "getting long"):
			compactions++
			textAnswer("SUMMARY OF EARLIER TALK")(w, nil)
		case strings.Contains(string(raw), "handoff summary"):
			summaries++
			textAnswer("HANDOFF")(w, nil)
		default:
			textAnswer("answer")(w, nil)
		}
	}))
	defer srv.Close()
	h := &host{}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "claude-opus-5-5"}, RuntimeOptions{Provider: &Anthropic{BaseURL: srv.URL, Client: srv.Client()}, WindowOf: windowOf(4000)})
	r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h)
	big := strings.Repeat("word ", 1200) // ~1500 tokens each
	for i := 0; i < 3; i++ {
		if _, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: fmt.Sprintf("msg %d %s", i, big)}}}); err != nil {
			t.Fatal(err)
		}
	}
	if compactions == 0 {
		t.Fatal("never compacted")
	}
	hist := r.history
	if !strings.Contains(hist[0].TextOf(), "SUMMARY OF EARLIER TALK") || hist[1].Role != "assistant" {
		t.Fatalf("history not compacted: %d msgs, first %q", len(hist), hist[0].TextOf()[:50])
	}
	if !strings.Contains(hist[len(hist)-2].TextOf(), "msg 2") {
		t.Error("recent message lost")
	}
	var notices int
	for _, e := range h.events {
		if c, ok := e.(runtime.Compaction); ok && c.Status == "completed" && c.Summary != "" {
			notices++
		}
	}
	if notices == 0 {
		t.Error("the compaction was not reported")
	}
	// Summarize: hidden; only its usage is reported, as a summary.
	before := len(h.events)
	hist = r.history
	s, err := r.Summarize(context.Background(), "Write a handoff summary.")
	if err != nil || s != "HANDOFF" || len(h.events) > before+1 {
		t.Fatalf("%q %v events %d→%d", s, err, before, len(h.events))
	}
	for _, e := range h.events[before:] {
		if u, ok := e.(runtime.Usage); !ok || u.Source != "summary" {
			t.Fatalf("summary emitted %#v", e)
		}
	}
	if len(r.history) != len(hist) || summaries != 1 {
		t.Error("summary changed the history")
	}
}

// A long prompt costs double at OpenAI: a chat is shortened before that,
// though the window is larger.
func TestShortensBeforeTheHigherPrice(t *testing.T) {
	for _, c := range []struct {
		kind string
		want int
	}{{domain.ProviderOpenAI, 272_000}, {domain.ProviderGoogle, 1_000_000}} {
		r := NewRuntime(runtime.Brain{Kind: "api", Model: "gpt-6-sol"}, RuntimeOptions{ProviderKind: c.kind, WindowOf: windowOf(1_000_000),
			CheapBelow: func(string) int { return 272_000 }})
		if got := r.workWindow(); got != c.want {
			t.Errorf("%s: %d, want %d", c.kind, got, c.want)
		}
	}
}
