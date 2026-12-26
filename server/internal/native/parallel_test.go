package native

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/mcpx"
	"acorn/internal/runtime"
)

// calls is one answer with several calls; each is "id tool".
func calls(input string, uses ...string) ChatResponse {
	m := Message{Role: "assistant"}
	for _, u := range uses {
		id, name, _ := strings.Cut(u, " ")
		m.Parts = append(m.Parts, Part{Type: "tool_use", ToolID: id, ToolName: name, Input: json.RawMessage(input)})
	}
	return ChatResponse{Message: m, StopReason: "tool_use"}
}

func opened(t *testing.T, h *host, replies ...ChatResponse) (*Runtime, *scripted) {
	t.Helper()
	p := &scripted{replies: replies}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: p})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, p
}

func (r *Runtime) addTool(name string, reads bool, run func(ctx context.Context) toolResult) {
	r.byName[name] = &tool{def: ToolDef{Name: name}, kind: "read", name: name, reads: reads,
		title: func(json.RawMessage) string { return name },
		run:   func(ctx context.Context, _ json.RawMessage) toolResult { return run(ctx) }}
}

func ids(parts []Part) string {
	var out []string
	for _, p := range parts {
		if p.Type == "tool_result" {
			out = append(out, p.ToolID+"="+p.Text)
		}
	}
	return strings.Join(out, " ")
}

func TestReadsRunTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &host{}
		r, p := opened(t, h, calls("{}", "t1 slow", "t2 fast"), say("ok"))
		fast := make(chan struct{})
		r.addTool("slow", true, func(context.Context) toolResult {
			select {
			case <-fast: // the second call has run while this one is at work
				return toolResult{Text: "one"}
			case <-time.After(5 * time.Second):
				return toolResult{Text: "alone", IsError: true}
			}
		})
		r.addTool("fast", true, func(context.Context) toolResult { close(fast); return toolResult{Text: "two"} })
		runTurn(t, r, "look")
		last := p.seen[1][len(p.seen[1])-1]
		if got := ids(last.Parts); got != "t1=one t2=two" {
			t.Errorf("results: %s", got)
		}
		var pending []string
		for _, e := range h.events {
			if c, ok := e.(runtime.ToolCall); ok && c.Status == "pending" {
				pending = append(pending, c.ID)
			}
		}
		if fmt.Sprint(pending) != "[t1 t2]" {
			t.Errorf("shown in the order %v", pending)
		}
	})
}

func TestReadsHaveALimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, p := opened(t, &host{}, ChatResponse{}, say("ok"))
		var now, most atomic.Int32
		r.addTool("look", true, func(context.Context) toolResult {
			n := now.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(time.Second)
			now.Add(-1)
			return toolResult{Text: "x"}
		})
		var uses []string
		for i := range 3 * maxParallel {
			uses = append(uses, fmt.Sprintf("t%d look", i))
		}
		p.replies[0] = calls("{}", uses...)
		runTurn(t, r, "look")
		if most.Load() != maxParallel {
			t.Errorf("%d calls at the same time", most.Load())
		}
		if n := len(p.seen[1][len(p.seen[1])-1].Parts); n != len(uses) {
			t.Errorf("%d results", n)
		}
	})
}

// A write waits for the reads before it, and the reads after it see it.
func TestWritesStayInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, p := opened(t, &host{}, calls("{}", "a look", "b look", "c write", "d look", "e look", "f write", "g look"), say("ok"))
		var value, reading atomic.Int32
		r.addTool("look", true, func(context.Context) toolResult {
			reading.Add(1)
			defer reading.Add(-1)
			time.Sleep(time.Second)
			return toolResult{Text: fmt.Sprint(value.Load())}
		})
		r.addTool("write", false, func(context.Context) toolResult {
			if n := reading.Load(); n != 0 {
				t.Errorf("a write beside %d reads", n)
			}
			time.Sleep(time.Second)
			return toolResult{Text: fmt.Sprintf("w%d", value.Add(1))}
		})
		runTurn(t, r, "go")
		if got := ids(p.seen[1][len(p.seen[1])-1].Parts); got != "a=0 b=0 c=w1 d=1 e=1 f=w2 g=2" {
			t.Errorf("results: %s", got)
		}
	})
}

func TestCancelEndsAllReads(t *testing.T) {
	h := &host{}
	var uses []string
	for i := range maxParallel + 2 {
		uses = append(uses, fmt.Sprintf("t%d wait", i))
	}
	r, _ := opened(t, h, calls("{}", append(uses, "last wait2")...))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var began atomic.Int32
	r.addTool("wait", true, func(ctx context.Context) toolResult {
		if began.Add(1) == maxParallel {
			cancel()
		}
		<-ctx.Done()
		return toolResult{Text: "stopped", IsError: true}
	})
	r.addTool("wait2", false, func(context.Context) toolResult { t.Error("ran after Stop"); return toolResult{} })
	res, err := r.Prompt(ctx, runtime.PromptRequest{Content: steerText("go")})
	if err != nil || res.StopReason != "cancelled" {
		t.Fatalf("%v %+v", err, res)
	}
	if n := began.Load(); n != maxParallel {
		t.Errorf("%d calls began", n)
	}
	// Every call has a result, or the next request is refused.
	results := map[string]bool{}
	for _, m := range r.history {
		for _, p := range m.Parts {
			if p.Type == "tool_result" {
				results[p.ToolID] = true
			}
		}
	}
	if len(results) != maxParallel+3 {
		t.Errorf("results for %d calls", len(results))
	}
	ended := map[string]bool{}
	for _, e := range h.events {
		if c, ok := e.(runtime.ToolCall); ok && c.Status == "failed" {
			ended[c.ID] = true
		}
	}
	for i := range maxParallel + 2 {
		if !ended[fmt.Sprintf("t%d", i)] {
			t.Errorf("t%d still runs in the thread", i)
		}
	}
}

// Only tools that Acorn itself says answer at once.
func TestWhatRunsTogether(t *testing.T) {
	server := func(names ...string) string { // a + says that the tool answers at once
		s := mcp.NewServer(&mcp.Implementation{Name: "x", Version: "1"}, nil)
		for _, n := range names {
			n, atOnce := strings.CutSuffix(n, "+")
			mcp.AddTool(s, &mcp.Tool{Name: n, Meta: mcp.Meta{mcpx.MetaAtOnce: atOnce}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{}, nil, nil
			})
		}
		srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	r := NewRuntime(runtime.Brain{Kind: "api", Model: "m"}, RuntimeOptions{Provider: &scripted{}})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir(), MCPServers: []runtime.MCPServer{
		{Name: "acorn", URL: server("page_read+", "ask_user", "mailbox_read", "computer_screenshot")},
		{Name: "crm", URL: server("page_read+")},
	}}, &host{}); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for name, want := range map[string]bool{
		"read_file": true, "list_dir": true, "acorn__page_read": true,
		"bash": false, "write_file": false, "edit_file": false, "web_fetch": false,
		"acorn__ask_user": false, "acorn__mailbox_read": false, "acorn__computer_screenshot": false, "crm__page_read": false, "unknown": false,
	} {
		if name != "unknown" && r.byName[name] == nil {
			t.Errorf("no tool %s", name)
		}
		if got := r.onlyReads(Part{ToolName: name}); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
