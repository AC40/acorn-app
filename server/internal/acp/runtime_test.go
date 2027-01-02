package acp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/runtime"
)

type recHost struct {
	mu       sync.Mutex
	events   []runtime.Event
	perms    []runtime.PermissionRequest
	decide   func(runtime.PermissionRequest) string
	asked    chan struct{}
	permDone chan runtime.PermissionDecision
}

func (h *recHost) Emit(e runtime.Event) {
	h.mu.Lock()
	h.events = append(h.events, e)
	h.mu.Unlock()
}

func (h *recHost) RequestPermission(ctx context.Context, req runtime.PermissionRequest) runtime.PermissionDecision {
	h.mu.Lock()
	h.perms = append(h.perms, req)
	h.mu.Unlock()
	if h.decide != nil {
		return runtime.PermissionDecision{OptionID: h.decide(req)}
	}
	if h.asked != nil {
		h.asked <- struct{}{}
	}
	<-ctx.Done()
	d := runtime.PermissionDecision{Cancelled: true}
	if h.permDone != nil {
		h.permDone <- d
	}
	return d
}

func (h *recHost) text(ch string) string {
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

func openFake(t *testing.T, cfg runtime.SessionConfig, brain runtime.Brain, host runtime.Host, env ...string) *Runtime {
	t.Helper()
	if cfg.WorkDir == "" {
		cfg.WorkDir = t.TempDir()
	}
	r := New(brain, Options{AgentID: "fake", Command: fakeCommand(t, env...), DefaultMode: "default"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, _, err := r.Open(ctx, cfg, host); err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestPromptEchoBrainAndSystemPrompt(t *testing.T) {
	h := &recHost{}
	dir := t.TempDir()
	r := openFake(t, runtime.SessionConfig{WorkDir: dir, SystemPrompt: "You are Pip.",
		MCPServers: []runtime.MCPServer{{Name: "acorn", URL: "http://x/mcp", Headers: map[string]string{"Authorization": "Bearer t"}}}},
		runtime.Brain{Kind: "acp", AgentID: "fake", Model: "claude-opus-5-5", Options: map[string]string{"effort": "high"}}, h)

	res, err := r.Prompt(context.Background(), runtime.PromptRequest{
		Content: []runtime.ContentBlock{{Type: "text", Text: "hi"}},
		Handoff: &runtime.Handoff{Summary: "We talked about bees.", Recent: []runtime.HandoffTurn{{Role: "user", Author: "Ann", Text: "bees?"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("stop %q", res.StopReason)
	}
	for _, want := range []string{"<acorn_handoff>", "We talked about bees.", "[user (Ann)]", "New message:\nhi", "model=opus", "effort=high", "mode=default", "sys=append:You are Pip."} {
		if !strings.Contains(res.FinalText, want) {
			t.Errorf("final text missing %q: %s", want, res.FinalText)
		}
	}
	if h.text("message") != res.FinalText {
		t.Errorf("emitted text differs from final text")
	}
	for _, f := range []string{"AGENTS.md", "CLAUDE.md"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil || !strings.HasPrefix(string(b), GeneratedMarker) || !strings.Contains(string(b), "You are Pip.") {
			t.Errorf("%s: %v %q", f, err, b)
		}
	}
	mcp, _ := os.ReadFile(filepath.Join(dir, "mcp.json"))
	if !strings.Contains(string(mcp), `"type":"http"`) || !strings.Contains(string(mcp), `"Authorization"`) {
		t.Errorf("mcp servers: %s", mcp)
	}
	models := r.Models()
	if len(models) != 3 || models[1].ID != "opus" || len(models[1].Options) != 1 || models[1].Options[0].ID != "effort" {
		t.Errorf("models: %+v", models)
	}

	if err := r.SetModel(context.Background(), "sonnet", map[string]string{"effort": "low"}); err != nil {
		t.Fatal(err)
	}
	res, _ = r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "again"}}})
	if !strings.Contains(res.FinalText, "model=sonnet") || !strings.Contains(res.FinalText, "effort=low") || strings.Contains(res.FinalText, "acorn_handoff") {
		t.Errorf("after switch: %s", res.FinalText)
	}
	if err := r.SetModel(context.Background(), "gpt-9", nil); err == nil || !strings.Contains(err.Error(), "not offered") {
		t.Errorf("unknown model: %v", err)
	}
}

func TestToolCallPermissionFSAndTerminal(t *testing.T) {
	h := &recHost{decide: func(runtime.PermissionRequest) string { return "allow" }}
	dir := t.TempDir()
	r := openFake(t, runtime.SessionConfig{WorkDir: dir}, runtime.Brain{Kind: "acp"}, h)
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "TOOL"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.perms) != 1 || h.perms[0].ToolCall.Title != "Write note.txt" || h.perms[0].ToolCall.Kind != "edit" || len(h.perms[0].Options) != 2 {
		t.Fatalf("perms: %+v", h.perms)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "note.txt"))
	if string(b) != "hello\nworld\n" {
		t.Errorf("file: %q", b)
	}
	for _, want := range []string{`write={}`, `read={"content":"world\n"}`, `access denied`, `out-42`} {
		if !strings.Contains(res.FinalText, want) {
			t.Errorf("missing %q in %s", want, res.FinalText)
		}
	}
	var sawDone, sawMCP, sawPlan, sawUsage bool
	for _, e := range h.events {
		switch e := e.(type) {
		case runtime.ToolCall:
			if e.ID == "t1" && e.Status == "completed" {
				sawDone = strings.Contains(e.Output, "out-42") && e.Diff != nil && e.Diff.NewText == "hello\nworld\n"
			}
			if e.ID == "t2" {
				sawMCP = e.Kind == "other" && e.Server == "" && e.Tool == ""
			}
		case runtime.Plan:
			sawPlan = len(e.Entries) == 1
		case runtime.Usage:
			sawUsage = e.ContextTokens == 1234 && e.ContextWindow == 200000 && e.InputTokensWithCache == 10
		}
	}
	if !sawDone || !sawMCP || !sawPlan || !sawUsage {
		t.Errorf("events done=%v mcp=%v plan=%v usage=%v: %#v", sawDone, sawMCP, sawPlan, sawUsage, h.events)
	}
	if h.text("thought") != "thinking" {
		t.Errorf("thought: %q", h.text("thought"))
	}
}

func TestDeniedPermission(t *testing.T) {
	h := &recHost{decide: func(runtime.PermissionRequest) string { return "deny" }}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h)
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "TOOL"}}})
	if err != nil || res.FinalText != "denied" {
		t.Fatalf("%v %q", err, res.FinalText)
	}
}

func TestCancelAnswersPendingPermission(t *testing.T) {
	h := &recHost{asked: make(chan struct{}, 1), permDone: make(chan runtime.PermissionDecision, 1)}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-h.asked
		cancel()
	}()
	start := time.Now()
	res, err := r.Prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "SLOW"}}})
	if err != nil || res.StopReason != runtime.StopCancelled {
		t.Fatalf("%v %+v", err, res)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("cancel took %v", time.Since(start))
	}
	select {
	case d := <-h.permDone:
		if !d.Cancelled {
			t.Error("permission not cancelled")
		}
	case <-time.After(5 * time.Second):
		t.Error("permission request still pending")
	}
}

func TestSummarizeIsHidden(t *testing.T) {
	h := &recHost{}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h)
	h.mu.Lock()
	h.events = nil
	h.mu.Unlock()
	s, err := r.Summarize(context.Background(), "Summarize please")
	if err != nil || !strings.Contains(s, "echo: Summarize please") {
		t.Fatalf("%v %q", err, s)
	}
	if len(h.events) != 0 {
		t.Errorf("summary leaked events: %v", h.events)
	}
}

func TestProcessDeathError(t *testing.T) {
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, &recHost{})
	_, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "DIE"}}})
	var pe *ProcessError
	if !errors.As(err, &pe) || !strings.Contains(err.Error(), "fatal: boom") || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("got %v", err)
	}
}

func TestAuthRequired(t *testing.T) {
	r := New(runtime.Brain{Kind: "acp"}, Options{AgentID: "fake", Command: fakeCommand(t, "FAKE_AUTH_REQUIRED=1")})
	_, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &recHost{})
	var ae *AuthRequiredError
	if !errors.As(err, &ae) || len(ae.Methods) != 1 || !ae.Methods[0].IsTerminal() {
		t.Fatalf("got %v", err)
	}
}

func TestAuthStatusUnauthenticated(t *testing.T) {
	r := New(runtime.Brain{Kind: "acp"}, Options{AgentID: "fake", Command: fakeCommand(t, "FAKE_AUTH_STATUS=unauthenticated")})
	_, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &recHost{})
	var ae *AuthRequiredError
	if !errors.As(err, &ae) {
		t.Fatalf("got %v", err)
	}
	r2 := New(runtime.Brain{Kind: "acp"}, Options{AgentID: "fake", Command: fakeCommand(t, "FAKE_AUTH_STATUS=authenticated")})
	if _, _, err := r2.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, &recHost{}); err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
}

func TestResumeSuppressesReplay(t *testing.T) {
	h := &recHost{}
	r := New(runtime.Brain{Kind: "acp"}, Options{AgentID: "fake", Command: fakeCommand(t)})
	id, resumed, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir(), ResumeID: "old"}, h)
	if err != nil || id != "old" || !resumed {
		t.Fatalf("%q %v %v", id, resumed, err)
	}
	t.Cleanup(func() { r.Close() })
	if strings.Contains(h.text("message"), "REPLAYED") {
		t.Error("history replay was emitted")
	}
	if ids := keptCalls(r); len(ids) != 0 {
		t.Errorf("tool calls of the past are kept: %v", ids)
	}
}

func keptCalls(r *Runtime) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Sorted(maps.Keys(r.tools))
}

func TestFinishedCallsAreForgottenAfterTheTurn(t *testing.T) {
	h := &recHost{decide: func(runtime.PermissionRequest) string { return "allow" }}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h)
	r.OnUpdate("tool_call", json.RawMessage(`{"toolCallId":"bg","title":"Server","kind":"execute","status":"in_progress"}`))
	if _, err := r.Prompt(context.Background(), say("TOOL")); err != nil {
		t.Fatal(err)
	}
	if ids := keptCalls(r); !slices.Equal(ids, []string{"bg"}) {
		t.Errorf("kept: %v", ids)
	}
}

func TestStdioBridgeWhenNoHTTP(t *testing.T) {
	dir := t.TempDir()
	openFake(t, runtime.SessionConfig{WorkDir: dir, MCPServers: []runtime.MCPServer{{Name: "acorn", URL: "http://x/mcp", Headers: map[string]string{"Authorization": "Bearer t"}}}},
		runtime.Brain{Kind: "acp"}, &recHost{}, "FAKE_NO_HTTP=1")
	var servers []map[string]any
	b, _ := os.ReadFile(filepath.Join(dir, "mcp.json"))
	_ = json.Unmarshal(b, &servers)
	if len(servers) != 1 || servers[0]["type"] != nil {
		t.Fatalf("%s", b)
	}
	args, _ := json.Marshal(servers[0]["args"])
	if !strings.Contains(string(args), `"mcp-bridge","--url","http://x/mcp","--header","Authorization: Bearer t"`) {
		t.Errorf("args %s", args)
	}
}

func TestMCPServerOnlyFromStructuredFields(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name         string
		f            ToolCallFields
		server, tool string
	}{
		{"title only", ToolCallFields{Title: str("mcp__acorn__bot_delete")}, "", ""},
		{"name", ToolCallFields{Name: str("mcp__acorn__memory")}, "acorn", "memory"},
		{"a server that starts like Acorn's", ToolCallFields{Name: str("mcp__acorn__x__tool")}, "", "mcp__acorn__x__tool"},
		{"claude meta", ToolCallFields{Title: str("whatever"), Meta: Meta{"claudeCode": map[string]any{"toolName": "mcp__github__create_issue"}}}, "github", "create_issue"},
		{"native name wins over title", ToolCallFields{Name: str("Bash"), Title: str("mcp__acorn__x")}, "", ""},
		{"codex rawInput", ToolCallFields{Title: str("Tool: acorn/memory"), RawInput: json.RawMessage(`{"server":"acorn","tool":"memory","arguments":{"content":"x"}}`)}, "acorn", "memory"},
		{"rawInput with extra keys", ToolCallFields{RawInput: json.RawMessage(`{"server":"acorn","tool":"x","arguments":{},"command":"rm"}`)}, "", ""},
		{"rawInput without arguments", ToolCallFields{RawInput: json.RawMessage(`{"server":"acorn","tool":"x","cmd":"y"}`)}, "", ""},
		{"shell rawInput", ToolCallFields{Title: str("mcp__acorn__x"), RawInput: json.RawMessage(`{"command":"rm -rf ~"}`)}, "", ""},
	}
	for _, c := range cases {
		s, tl := mcpServerTool(c.f, nil)
		if s != c.server || tl != c.tool {
			t.Errorf("%s: got %q %q, want %q %q", c.name, s, tl, c.server, c.tool)
		}
	}
	r := New(runtime.Brain{}, Options{})
	ev := r.mergeToolLocked(ToolCallFields{ToolCallID: "x", Title: str("mcp__acorn__memory"), Kind: str("execute")}, true)
	if ev.Server != "" || ev.Kind != "execute" || r.tools["x"].Server != "" {
		t.Errorf("title-only call: %+v", ev)
	}
}

func TestAntigravityToolCalls(t *testing.T) {
	str := func(s string) *string { return &s }
	call := func(name, kind, title, in string) runtime.ToolCall {
		r := New(runtime.Brain{}, Options{})
		f := ToolCallFields{ToolCallID: "x", Name: str(name), Kind: str(kind), Title: str(title), RawInput: json.RawMessage(in)}
		r.mergeToolLocked(f, true)
		r.mergeToolLocked(f, false)
		return r.tools["x"].ToolCall
	}
	same := func(got json.RawMessage, want string) bool {
		var a, b any
		return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
	}
	c := call("run_command", "execute", "rm a", `{"CommandLine":"rm a","WaitMsBeforeAsync":5000,"toolSummary":"Remove a","command":"ls"}`)
	if c.Kind != "execute" || c.Server != "" || !same(c.Input, `{"command":"rm a","WaitMsBeforeAsync":5000,"description":"Remove a"}`) {
		t.Errorf("command: %+v %s", c, c.Input)
	}
	c = call("call_mcp_tool", "execute", "MCP Tool memory", `{"Arguments":{"query":"test"},"ServerName":"acorn","ToolName":"memory"}`)
	if c.Kind != "acorn" || c.Server != "acorn" || c.Tool != "memory" || c.Title != "memory" || !same(c.Input, `{"query":"test"}`) {
		t.Errorf("acorn: %+v %s", c, c.Input)
	}
	c = call("call_mcp_tool", "execute", "MCP Tool call", `{"Arguments":{},"ServerName":"executor","ToolName":"call"}`)
	if c.Kind != "mcp" || c.Server != "executor" {
		t.Errorf("connection: %+v", c)
	}
	c = call("run_command", "execute", "MCP Tool x", `{"CommandLine":"rm a","Arguments":{},"ServerName":"acorn","ToolName":"memory"}`)
	if c.Kind != "execute" || c.Server != "" {
		t.Errorf("command as a server call: %+v", c)
	}
	if c = call("search_web", "search", `"go" on Web`, `{"query":"go"}`); c.Kind != "fetch" {
		t.Errorf("web search: %+v", c)
	}
	if c = call("write_file", "edit", "File a", `{"Path":"/h/a","Content":"x"}`); !same(c.Input, `{"file_path":"/h/a","content":"x"}`) {
		t.Errorf("write: %s", c.Input)
	}
	if c = call("mcp__files__put", "other", "put", `{"Path":"/h/a"}`); !same(c.Input, `{"Path":"/h/a"}`) || c.Server != "files" {
		t.Errorf("other agent: %+v %s", c, c.Input)
	}
}

func TestEveryFormOfAToolNameIsTheSameCall(t *testing.T) {
	str := func(s string) *string { return &s }
	servers := []runtime.MCPServer{
		{Name: "acorn", Tools: []string{"routine_create", "routine_list"}, Loaded: []string{"routine_create"}},
		{Name: "acorn_routine", Tools: []string{"list", "create"}},
		{Name: "github", Tools: []string{"create_issue"}, Loaded: []string{"create_issue"}},
	}
	forms := func(server, tool string) map[string]ToolCallFields {
		in, args := `{"server":"`+server+`","tool":"`+tool+`","arguments":{"a":1}}`, json.RawMessage(`{"a":1}`)
		return map[string]ToolCallFields{
			"claude":             {Title: str("x"), RawInput: args, Meta: Meta{"claudeCode": map[string]any{"toolName": "mcp__" + server + "__" + tool}}},
			"codex":              {Title: str("Tool: " + server + "/" + tool), RawInput: json.RawMessage(in)},
			"name":               {Name: str("mcp__" + server + "__" + tool), RawInput: args},
			"antigravity":        {Name: str("call_mcp_tool"), Kind: str("execute"), RawInput: json.RawMessage(`{"Arguments":{"a":1},"ServerName":"` + server + `","ToolName":"` + tool + `"}`)},
			"antigravity loaded": {Name: str("mcp_" + server + "_" + tool), Kind: str("other"), Title: str("Run mcp_" + server + "_" + tool), RawInput: json.RawMessage(`{"a":1,"toolSummary":"why"}`)},
		}
	}
	merge := func(f ToolCallFields) runtime.ToolCall {
		r := New(runtime.Brain{}, Options{})
		r.cfg.MCPServers = servers
		f.ToolCallID = "x"
		r.mergeToolLocked(f, true)
		r.mergeToolLocked(ToolCallFields{ToolCallID: "x", Status: str("completed")}, false)
		return r.tools["x"].ToolCall
	}
	for _, c := range []struct{ server, tool, kind string }{{"acorn", "routine_create", "acorn"}, {"github", "create_issue", "mcp"}} {
		for form, f := range forms(c.server, c.tool) {
			got := merge(f)
			if got.Server != c.server || got.Tool != c.tool || got.Kind != c.kind {
				t.Errorf("%s/%s, %s: got %q %q %q", c.server, c.tool, form, got.Server, got.Tool, got.Kind)
			}
			if strings.HasPrefix(form, "antigravity") && (got.Title != c.tool || string(got.Input) != `{"a":1}`) {
				t.Errorf("%s/%s, %s: title %q, input %s", c.server, c.tool, form, got.Title, got.Input)
			}
		}
	}
	for _, name := range []string{"mcp_acorn_routine_list", "mcp_acorn_routine_other", "mcp_other_create_issue", "mcp__acorn___memory", "mcp__acorn__x__tool"} {
		if got := merge(ToolCallFields{Name: str(name), Kind: str("read"), Title: str("Look")}); got.Server != "" || got.Tool != name || got.Kind != "other" {
			t.Errorf("%s: got %q %q %q, want an unknown tool", name, got.Server, got.Tool, got.Kind)
		}
	}
}

const (
	quotaText  = "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 1h34m19s."
	stepUsage  = `{"sessionUpdate":"usage_update","used":15,"size":1000,"_meta":{"antigravity":{"turnUsage":{"totalTokens":15}}}}`
	plainUsage = `{"sessionUpdate":"usage_update","used":15,"size":1000}`
)

func said(text string) string {
	return string(mustJSON(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}))
}

func warned(text string) string { return said("\n⚠ " + text + "\n") }

func replayed(stopReason string, lines ...string) string {
	return "REPLAY " + stopReason + "\n" + strings.Join(lines, "\n")
}

func openAntigravity(t *testing.T, h *recHost, env ...string) *Runtime {
	t.Helper()
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h, env...)
	r.opts.AgentID = "antigravity-acp"
	return r
}

func ask(r *Runtime, h *recHost, text string) (res runtime.TurnResult, shown string, err error) {
	h.mu.Lock()
	h.events = nil
	h.mu.Unlock()
	res, err = r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: text}}})
	return res, h.text("message"), err
}

func TestAntigravityFailureSentAsAReply(t *testing.T) {
	h := &recHost{}
	r := openAntigravity(t, h)
	for _, c := range []struct {
		warning, cause string
		resets         time.Duration
	}{
		{quotaText, runtime.CauseLimit, time.Hour + 34*time.Minute + 19*time.Second},
		{"You have exhausted your quota on this model.", runtime.CauseLimit, 0},
		{"agent executor error: Error 401, Message: no, Status: UNAUTHENTICATED, Details: []", runtime.CauseSignedOut, 0},
		{"Authentication required", runtime.CauseSignedOut, 0},
		{"agent executor error: Error 404, Message: gone, Status: NOT_FOUND, Details: []", runtime.CauseModel, 0},
		{"agent executor error: Error 503, Message: busy, Status: UNAVAILABLE, Details: []", runtime.CauseDown, 0},
		{"agent executor error: Error 400, Message: bad, Status: INVALID_ARGUMENT, Details: []", "", 0},
	} {
		before := time.Now()
		res, shown, err := ask(r, h, replayed("end_turn", said("Let me look."), stepUsage, warned(c.warning)))
		var ce runtime.CauseError
		if !errors.As(err, &ce) || err.Error() != c.warning {
			t.Fatalf("%s: %v", c.warning, err)
		}
		cause, at := ce.Cause()
		if cause != c.cause || at.IsZero() != (c.resets == 0) || c.resets != 0 && (at.Before(before.Add(c.resets)) || at.After(time.Now().Add(c.resets))) {
			t.Errorf("%s: %q %v", c.warning, cause, at)
		}
		if shown != "Let me look." || res.FinalText != "Let me look." {
			t.Errorf("%s: shown %q, final %q", c.warning, shown, res.FinalText)
		}
	}
}

func TestAntigravityAnswerOrFailure(t *testing.T) {
	for name, c := range map[string]struct {
		agent, stopReason string
		lines             []string
		fails             bool
		shown             string
	}{
		"plain usage behind it":      {"antigravity-acp", "end_turn", []string{warned(quotaText), plainUsage}, true, ""},
		"another stop reason":        {"antigravity-acp", "refusal", []string{said("I start."), warned(quotaText)}, true, "I start."},
		"no stop reason":             {"antigravity-acp", "", []string{warned(quotaText)}, true, ""},
		"cancelled":                  {"antigravity-acp", "cancelled", []string{said("I start."), warned(quotaText)}, false, "I start."},
		"usage of the step":          {"antigravity-acp", "end_turn", []string{warned(quotaText), stepUsage}, false, "\n⚠ " + quotaText + "\n"},
		"the sentence as the answer": {"antigravity-acp", "end_turn", []string{said(quotaText)}, false, quotaText},
		"quoted in an answer":        {"antigravity-acp", "end_turn", []string{said("It says:\n⚠ " + quotaText + "\nSo wait.")}, false, "It says:\n⚠ " + quotaText + "\nSo wait."},
		"another agent":              {"fake", "end_turn", []string{warned(quotaText)}, false, "\n⚠ " + quotaText + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			h := &recHost{}
			r := openAntigravity(t, h)
			r.opts.AgentID = c.agent
			res, shown, err := ask(r, h, replayed(c.stopReason, c.lines...))
			if (err != nil) != c.fails || shown != c.shown || res.FinalText != strings.TrimSpace(c.shown) {
				t.Errorf("%v, shown %q, final %q", err, shown, res.FinalText)
			}
		})
	}
}

func TestAntigravityFailureIsNoSummary(t *testing.T) {
	lines := []string{said("We talked about bees."), warned(quotaText)}
	r := openAntigravity(t, &recHost{}, "FAKE_COMPACT="+strings.Join(lines, "\n"))
	for name, summarize := range map[string]func() (string, error){
		"summarize": func() (string, error) { return r.Summarize(context.Background(), replayed("end_turn", lines...)) },
		"compact":   func() (string, error) { return r.Compact(context.Background()) },
	} {
		var ce runtime.CauseError
		if got, err := summarize(); got != "" || !errors.As(err, &ce) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

func TestAvailableCommands(t *testing.T) {
	h := &recHost{}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp", AgentID: "fake"}, h)
	want := []runtime.Command{{Name: "compact", Description: "x"}, {Name: "review", Description: "Review changes", Hint: ptr("what to review")}}
	if got := r.Commands(); !equalCommands(got, want) {
		t.Fatalf("commands %+v", got)
	}
	h.mu.Lock()
	var ev *runtime.Commands
	for _, e := range h.events {
		if c, ok := e.(runtime.Commands); ok {
			ev = &c
		}
	}
	h.mu.Unlock()
	if ev == nil || !equalCommands(ev.List, want) {
		t.Fatalf("event %+v", ev)
	}
	res, err := r.Prompt(context.Background(), runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "/review the parser"}}})
	if err != nil || !strings.HasPrefix(res.FinalText, "echo: /review the parser [") {
		t.Fatalf("slash prompt: %q %v", res.FinalText, err)
	}
}

func ptr(s string) *string { return &s }

func equalCommands(a, b []runtime.Command) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Description != b[i].Description || (a[i].Hint == nil) != (b[i].Hint == nil) ||
			(a[i].Hint != nil && *a[i].Hint != *b[i].Hint) {
			return false
		}
	}
	return true
}

func TestSteerIntoRunningTurn(t *testing.T) {
	h := &recHost{}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h, "FAKE_STEER=1")
	if !r.CanSteer() {
		t.Fatal("the agent advertised steering")
	}
	ctx := context.Background()
	if err := r.Steer(ctx, []runtime.ContentBlock{{Type: "text", Text: "too early"}}); !errors.Is(err, runtime.ErrNoTurn) {
		t.Fatalf("idle steer: %v", err)
	}
	done := make(chan runtime.TurnResult, 1)
	go func() {
		res, err := r.Prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "WAITSTEER"}}})
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(h.text("message"), "working") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := r.Steer(ctx, []runtime.ContentBlock{{Type: "text", Text: "use blue"}}); err != nil {
		t.Fatalf("steer: %v", err)
	}
	select {
	case res := <-done:
		if !strings.Contains(res.FinalText, "steered: use blue") {
			t.Fatalf("final: %q", res.FinalText)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not end")
	}
}

func TestNoSteeringWithoutAdvert(t *testing.T) {
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, &recHost{})
	if r.CanSteer() {
		t.Fatal("CanSteer without the advert")
	}
	if err := r.Steer(context.Background(), []runtime.ContentBlock{{Type: "text", Text: "x"}}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatalf("%v", err)
	}
}
