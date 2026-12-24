package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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

	// Switch model inside the session.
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
				// Only a title names the tool: it is not trusted as an MCP call.
				sawMCP = e.Kind == "other" && e.Server == "" && e.Tool == ""
			}
		case runtime.Plan:
			sawPlan = len(e.Entries) == 1
		case runtime.Usage:
			sawUsage = e.ContextTokens == 1234 && e.ContextWindow == 200000 && e.InputTokens == 10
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
	h := &recHost{permDone: make(chan runtime.PermissionDecision, 1)}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(500 * time.Millisecond)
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
	h.events = nil // the command list sent while the session opened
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

// An agent that creates sessions without credentials but reports
// "unauthenticated" through auth/status must still count as signed out.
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
	if r2.AuthState() != "authenticated" {
		t.Error(r2.AuthState())
	}
}

func TestResumeSuppressesReplay(t *testing.T) {
	h := &recHost{}
	r := openFake(t, runtime.SessionConfig{ResumeID: "old"}, runtime.Brain{Kind: "acp"}, h)
	if r.SessionID() != "old" {
		t.Fatal(r.SessionID())
	}
	if strings.Contains(h.text("message"), "REPLAYED") {
		t.Error("history replay was emitted")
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

func TestFSPolicySymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	shared := t.TempDir()
	_ = os.Symlink(shared, filepath.Join(root, "shared"))
	_ = os.Symlink(outside, filepath.Join(root, "escape"))
	p := NewFSPolicy(root)
	if err := p.WriteTextFile(filepath.Join(root, "shared", "a.txt"), "x"); err != nil {
		t.Errorf("shared write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(shared, "a.txt")); err != nil {
		t.Error(err)
	}
	if err := p.WriteTextFile(filepath.Join(root, "escape", "b.txt"), "x"); err == nil {
		t.Error("escape via symlink allowed")
	}
	if err := p.WriteTextFile(filepath.Join(root, "..", "c.txt"), "x"); err == nil {
		t.Error("dotdot allowed")
	}
	if _, err := p.ReadTextFile("rel.txt", nil, nil); err == nil {
		t.Error("relative path allowed")
	}
}

func TestTerminalOutputLimit(t *testing.T) {
	ts := &Terminals{Dir: t.TempDir(), Env: os.Environ()}
	lim := int64(10)
	id, err := ts.Create(CreateTerminalRequest{Command: "printf 'abcdefghijklmnopqrstuvwxyz'", OutputByteLimit: &lim})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := ts.Wait(context.Background(), id)
	out, _ := ts.Output(id)
	if *st.ExitCode != 0 || out.Output != "qrstuvwxyz" || !out.Truncated {
		t.Errorf("%+v %+v", st, out)
	}
	id2, _ := ts.Create(CreateTerminalRequest{Command: "sleep", Args: []string{"30"}})
	start := time.Now()
	_ = ts.Kill(id2)
	st2, _ := ts.Wait(context.Background(), id2)
	if st2.Signal == nil || time.Since(start) > 5*time.Second {
		t.Errorf("kill: %+v", st2)
	}
}

func TestStripANSIAndMatch(t *testing.T) {
	in := "\x1b[2J\x1b[1;1HVisit\x1b[5Chttps://x.y/z\x1b[0m\r\ncode: \x1b[1mAB12-CD34\x1b[0m"
	got := StripANSI(in)
	if !strings.Contains(got, "https://x.y/z") || !strings.Contains(got, "AB12-CD34") || strings.Contains(got, "\x1b") {
		t.Errorf("%q", got)
	}
	opts := []ConfigSelectOption{{Value: "default", Name: "Default"}, {Value: "opus", Name: "Opus 5.5"}, {Value: "sonnet", Name: "Sonnet 5.5"}}
	for want, exp := range map[string]string{"claude-opus-5-5": "opus", "Sonnet 5.5": "sonnet", "opus": "opus", "default": "default"} {
		if v, _ := matchValue(want, opts); v != exp {
			t.Errorf("%s → %s", want, v)
		}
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
		{"name", ToolCallFields{Name: str("mcp__acorn__memory_save")}, "acorn", "memory_save"},
		{"claude meta", ToolCallFields{Title: str("whatever"), Meta: Meta{"claudeCode": map[string]any{"toolName": "mcp__github__create_issue"}}}, "github", "create_issue"},
		{"native name wins over title", ToolCallFields{Name: str("Bash"), Title: str("mcp__acorn__x")}, "", ""},
		{"codex rawInput", ToolCallFields{Title: str("Tool: acorn/memory_save"), RawInput: json.RawMessage(`{"server":"acorn","tool":"memory_save","arguments":{"content":"x"}}`)}, "acorn", "memory_save"},
		{"rawInput with extra keys", ToolCallFields{RawInput: json.RawMessage(`{"server":"acorn","tool":"x","arguments":{},"command":"rm"}`)}, "", ""},
		{"rawInput without arguments", ToolCallFields{RawInput: json.RawMessage(`{"server":"acorn","tool":"x","cmd":"y"}`)}, "", ""},
		{"shell rawInput", ToolCallFields{Title: str("mcp__acorn__x"), RawInput: json.RawMessage(`{"command":"rm -rf ~"}`)}, "", ""},
	}
	for _, c := range cases {
		s, tl := mcpServerTool(c.f)
		if s != c.server || tl != c.tool {
			t.Errorf("%s: got %q %q, want %q %q", c.name, s, tl, c.server, c.tool)
		}
	}
	// A title-only tool call keeps the agent's kind and gets no server, so
	// the engine does not auto-allow it.
	r := &Runtime{tools: map[string]*runtime.ToolCall{}, started: map[string]time.Time{}}
	ev := r.mergeTool(ToolCallFields{ToolCallID: "x", Title: str("mcp__acorn__memory_save"), Kind: str("execute")}, true)
	if ev.Server != "" || ev.Kind != "execute" || r.tools["x"].Server != "" {
		t.Errorf("title-only call: %+v", ev)
	}
}

// The messages are those of Antigravity 1.5.32.
func TestAntigravityToolCalls(t *testing.T) {
	str := func(s string) *string { return &s }
	call := func(name, kind, title, in string) runtime.ToolCall {
		r := &Runtime{tools: map[string]*runtime.ToolCall{}, started: map[string]time.Time{}}
		f := ToolCallFields{ToolCallID: "x", Name: str(name), Kind: str(kind), Title: str(title), RawInput: json.RawMessage(in)}
		r.mergeTool(f, true)
		r.mergeTool(f, false) // each update repeats all fields
		return *r.tools["x"]
	}
	same := func(got json.RawMessage, want string) bool {
		var a, b any
		return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
	}
	c := call("run_command", "execute", "rm a", `{"CommandLine":"rm a","WaitMsBeforeAsync":5000,"toolSummary":"Remove a","command":"ls"}`)
	if c.Kind != "execute" || c.Server != "" || !same(c.Input, `{"command":"rm a","WaitMsBeforeAsync":5000,"description":"Remove a"}`) {
		t.Errorf("command: %+v %s", c, c.Input)
	}
	c = call("call_mcp_tool", "execute", "MCP Tool memory_search", `{"Arguments":{"query":"test"},"ServerName":"acorn","ToolName":"memory_search"}`)
	if c.Kind != "acorn" || c.Server != "acorn" || c.Tool != "memory_search" || c.Title != "memory_search" || !same(c.Input, `{"query":"test"}`) {
		t.Errorf("acorn: %+v %s", c, c.Input)
	}
	c = call("call_mcp_tool", "execute", "MCP Tool call", `{"Arguments":{},"ServerName":"executor","ToolName":"call"}`)
	if c.Kind != "mcp" || c.Server != "executor" {
		t.Errorf("connection: %+v", c)
	}
	// A command cannot pass itself off as a call to Acorn.
	c = call("run_command", "execute", "MCP Tool x", `{"CommandLine":"rm a","Arguments":{},"ServerName":"acorn","ToolName":"memory_search"}`)
	if c.Kind != "execute" || c.Server != "" {
		t.Errorf("command as a server call: %+v", c)
	}
	if c = call("search_web", "search", `"go" on Web`, `{"query":"go"}`); c.Kind != "fetch" {
		t.Errorf("web search: %+v", c)
	}
	if c = call("write_file", "edit", "File a", `{"Path":"/h/a","Content":"x"}`); !same(c.Input, `{"file_path":"/h/a","content":"x"}`) {
		t.Errorf("write: %s", c.Input)
	}
	// The same names from another agent stay as they are.
	if c = call("mcp__files__put", "other", "put", `{"Path":"/h/a"}`); !same(c.Input, `{"Path":"/h/a"}`) || c.Server != "files" {
		t.Errorf("other agent: %+v %s", c, c.Input)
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
	// A slash command reaches the agent unchanged.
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

func TestFSPolicyReadOnlyRoots(t *testing.T) {
	work, lib := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(lib, "SKILL.md"), []byte("hi"), 0o644)
	p := NewFSPolicy(work).WithReadOnly(lib)
	if s, err := p.ReadTextFile(filepath.Join(lib, "SKILL.md"), nil, nil); err != nil || s != "hi" {
		t.Fatalf("read: %q %v", s, err)
	}
	if err := p.WriteTextFile(filepath.Join(lib, "SKILL.md"), "changed"); err == nil {
		t.Fatal("write into a read-only root was allowed")
	}
	if err := p.WriteTextFile(filepath.Join(work, "a.txt"), "ok"); err != nil {
		t.Fatal(err)
	}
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
