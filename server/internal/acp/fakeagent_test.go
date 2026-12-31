package acp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("ACORN_FAKE_AGENT") == "1" {
		runFakeAgent()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeCommand(t *testing.T, extra ...string) Command {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := BuildEnv(os.Environ(), map[string]string{"ACORN_FAKE_AGENT": "1"})
	env = append(env, extra...)
	return Command{Path: exe, Args: []string{"-test.run=^$"}, Env: env}
}

type fakeAgent struct {
	out       *json.Encoder
	outMu     sync.Mutex
	nextID    int
	pending   map[int]chan json.RawMessage
	mu        sync.Mutex
	cancel    chan struct{}
	model     string
	effort    string
	mode      string
	cwd       string
	sysPromp  string
	steerCh   chan string
	steering  bool
	kidCancel chan struct{}
}

func (f *fakeAgent) send(v any) {
	f.outMu.Lock()
	defer f.outMu.Unlock()
	_ = f.out.Encode(v)
}

func (f *fakeAgent) notify(update map[string]any) {
	f.send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s1", "update": update}})
}

func (f *fakeAgent) call(method string, params any) json.RawMessage {
	f.mu.Lock()
	f.nextID++
	id := f.nextID
	ch := make(chan json.RawMessage, 1)
	f.pending[id] = ch
	f.mu.Unlock()
	f.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	return <-ch
}

func (f *fakeAgent) config() []map[string]any {
	modes := []map[string]any{{"value": "default", "name": "Manual"}, {"value": "auto", "name": "Auto"}}
	for _, m := range strings.Fields(os.Getenv("FAKE_MODES")) {
		modes = append(modes, map[string]any{"value": m, "name": m})
	}
	return []map[string]any{
		{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": f.model, "options": []map[string]any{
			{"value": "default", "name": "Default (recommended)"},
			{"value": "opus", "name": "Opus 5.5", "description": "big"},
			{"value": "sonnet", "name": "Sonnet 5.5"},
		}},
		{"id": "effort", "name": "Effort", "category": "thought_level", "type": "select", "currentValue": f.effort, "options": []map[string]any{
			{"value": "low", "name": "Low"}, {"value": "high", "name": "High"},
		}},
		{"id": "mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": f.mode, "options": []map[string]any{
			{"group": "g", "name": "Modes", "options": modes},
		}},
	}
}

func runFakeAgent() {
	f := &fakeAgent{out: json.NewEncoder(os.Stdout), pending: map[int]chan json.RawMessage{}, cancel: make(chan struct{}, 1), steerCh: make(chan string, 1), kidCancel: make(chan struct{}, 4), model: "default", effort: "low", mode: "auto"}
	fmt.Fprintln(os.Stderr, "fake agent starting")
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var m struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
			Result json.RawMessage  `json:"result"`
			Error  json.RawMessage  `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" && m.ID != nil {
			var id int
			_ = json.Unmarshal(*m.ID, &id)
			f.mu.Lock()
			ch := f.pending[id]
			delete(f.pending, id)
			f.mu.Unlock()
			if ch != nil {
				if len(m.Error) > 0 {
					ch <- m.Error
				} else {
					ch <- m.Result
				}
			}
			continue
		}
		if m.Method == "session/cancel" && strings.Contains(string(m.Params), `"kid`) {
			f.kidCancel <- struct{}{}
			continue
		}
		if m.Method == "session/cancel" {
			select {
			case f.cancel <- struct{}{}:
			default:
			}
			continue
		}
		if m.ID == nil {
			continue
		}
		id := *m.ID
		go f.handle(id, m.Method, m.Params)
	}
}

func (f *fakeAgent) reply(id json.RawMessage, result any) {
	f.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (f *fakeAgent) fail(id json.RawMessage, code int, msg string) {
	f.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
}

func (f *fakeAgent) handle(id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "initialize":
		auth := map[string]any{}
		if os.Getenv("FAKE_AUTH_STATUS") != "" {
			auth["status"] = map[string]any{}
		}
		meta := map[string]any{}
		if os.Getenv("FAKE_STEER") != "" {
			meta["steering"] = map[string]any{"supported": true}
		}
		f.reply(id, map[string]any{
			"_meta":           meta,
			"protocolVersion": 1,
			"agentCapabilities": map[string]any{
				"auth":                auth,
				"loadSession":         true,
				"promptCapabilities":  map[string]any{"image": true},
				"mcpCapabilities":     map[string]any{"http": os.Getenv("FAKE_NO_HTTP") == ""},
				"sessionCapabilities": map[string]any{"systemPrompt": map[string]any{}, "close": map[string]any{}},
			},
			"authMethods": []map[string]any{{"id": "login", "name": "Log in", "type": "terminal", "args": []string{"--login"}}},
		})
	case "auth/status":
		f.reply(id, map[string]any{"state": os.Getenv("FAKE_AUTH_STATUS")})
	case "session/new", "session/load":
		if os.Getenv("FAKE_AUTH_REQUIRED") != "" {
			f.fail(id, -32000, "Authentication required")
			return
		}
		var p struct {
			Cwd          string `json:"cwd"`
			SystemPrompt *struct {
				Mode    string `json:"mode"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"systemPrompt"`
			MCPServers []json.RawMessage `json:"mcpServers"`
		}
		_ = json.Unmarshal(params, &p)
		f.cwd = p.Cwd
		if p.SystemPrompt != nil && len(p.SystemPrompt.Content) > 0 {
			f.sysPromp = p.SystemPrompt.Mode + ":" + p.SystemPrompt.Content[0].Text
		}
		_ = os.WriteFile(filepath.Join(p.Cwd, "mcp.json"), mustJSON(p.MCPServers), 0o644)
		if method == "session/load" {
			f.notify(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "REPLAYED HISTORY"}})
			f.notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "old", "title": "cat big", "kind": "execute", "status": "completed", "rawInput": map[string]any{"command": "cat big"}})
			f.reply(id, map[string]any{"configOptions": f.config()})
			return
		}
		f.notify(map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []map[string]any{
			{"name": "compact", "description": "x"},
			{"name": "review", "description": "Review changes", "input": map[string]any{"hint": "what to review"}}}})
		f.reply(id, map[string]any{"sessionId": "s1", "configOptions": f.config()})
	case "session/set_config_option":
		var p struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		_ = json.Unmarshal(params, &p)
		if p.ConfigID == "mode" && os.Getenv("FAKE_MODE_FAILS") != "" {
			f.fail(id, -32603, "cannot set the mode")
			return
		}
		switch p.ConfigID {
		case "model":
			f.model = p.Value
		case "effort":
			f.effort = p.Value
		case "mode":
			f.mode = p.Value
		}
		f.reply(id, map[string]any{"configOptions": f.config()})
	case "_fake/hooks/list":
		f.reply(id, map[string]any{"hooks": []map[string]any{{"key": "k", "command": "acorn hook", "currentHash": "h",
			"eventName": "preToolUse", "enabled": true, "trustStatus": os.Getenv("FAKE_HOOK")}}})
	case "session/close":
		f.reply(id, map[string]any{})
	case "_session/steering":
		var p struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
			Meta struct {
				Steering struct {
					IdleBehavior string `json:"idleBehavior"`
				} `json:"steering"`
			} `json:"_meta"`
		}
		_ = json.Unmarshal(params, &p)
		text := ""
		for _, b := range p.Prompt {
			text += b.Text
		}
		f.mu.Lock()
		active := f.steering
		f.mu.Unlock()
		if !active {
			if p.Meta.Steering.IdleBehavior != "promptRequired" {
				f.fail(id, -32602, "expected idleBehavior promptRequired")
				return
			}
			f.reply(id, map[string]any{"outcome": "promptRequired", "reason": "noRunningTurn"})
			return
		}
		f.steerCh <- text
		f.reply(id, map[string]any{"outcome": "injected"})
	case "session/prompt":
		var p struct {
			Prompt []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"prompt"`
		}
		_ = json.Unmarshal(params, &p)
		text := ""
		for _, b := range p.Prompt {
			text += b.Text
		}
		f.prompt(id, text)
	default:
		f.fail(id, -32601, "method not found: "+method)
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func (f *fakeAgent) say(s string) {
	f.notify(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": s}})
}

func (f *fakeAgent) compact(id json.RawMessage) {
	for _, line := range strings.Split(os.Getenv("FAKE_COMPACT"), "\n") {
		if strings.HasPrefix(line, "{") {
			f.send(map[string]any{"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{"sessionId": "s1", "update": json.RawMessage(line)}})
		} else if line != "" {
			f.say(line)
		}
	}
	f.reply(id, map[string]any{"stopReason": "end_turn"})
}

func (f *fakeAgent) prompt(id json.RawMessage, text string) {
	switch {
	case text == "/compact":
		f.compact(id)
	case strings.Contains(text, "DIE"):
		fmt.Fprintln(os.Stderr, "fatal: boom")
		os.Exit(3)
	case strings.Contains(text, "SLOW"):
		f.say("working…")
		go f.call("session/request_permission", map[string]any{"sessionId": "s1", "toolCall": map[string]any{"toolCallId": "t9", "title": "slow"}, "options": []map[string]any{{"optionId": "ok", "name": "OK", "kind": "allow_once"}}})
		select {
		case <-f.cancel:
			f.reply(id, map[string]any{"stopReason": "cancelled"})
		case <-time.After(20 * time.Second):
			f.reply(id, map[string]any{"stopReason": "end_turn"})
		}
		return
	case strings.Contains(text, "WAITSTEER"):
		f.mu.Lock()
		f.steering = true
		f.mu.Unlock()
		f.say("working…")
		var got string
		select {
		case got = <-f.steerCh:
		case <-f.cancel:
		case <-time.After(10 * time.Second):
		}
		f.mu.Lock()
		f.steering = false
		f.mu.Unlock()
		f.say(" steered: " + got)
		f.reply(id, map[string]any{"stopReason": "end_turn"})
		return
	case strings.Contains(text, "SUBAGENT"):
		f.subagents(id, text)
	case strings.Contains(text, "AGYSAYS "):
		_, chunk, _ := strings.Cut(text, "AGYSAYS ")
		step := map[string]any{"sessionUpdate": "usage_update", "used": 15, "size": 1000,
			"_meta": map[string]any{"antigravity": map[string]any{"turnUsage": map[string]any{"totalTokens": 15}}}}
		f.say("Let me look.")
		f.notify(step)
		f.say("\n⚠ " + strings.TrimPrefix(chunk, "REPLY ") + "\n")
		if strings.HasPrefix(chunk, "REPLY ") {
			f.notify(step)
		}
		f.reply(id, map[string]any{"stopReason": "end_turn"})
	case strings.Contains(text, "SHELL"):
		f.shell(id)
	case strings.Contains(text, "TOOL"):
		f.notify(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "thinking"}})
		f.notify(map[string]any{"sessionUpdate": "plan", "entries": []map[string]any{{"content": "write file", "priority": "high", "status": "in_progress"}}})
		f.notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Write note.txt", "kind": "edit", "status": "pending", "rawInput": map[string]any{"path": "note.txt"}})
		res := f.call("session/request_permission", map[string]any{"sessionId": "s1", "toolCall": map[string]any{"toolCallId": "t1"}, "options": []map[string]any{
			{"optionId": "allow", "name": "Allow", "kind": "allow_once"}, {"optionId": "deny", "name": "Deny", "kind": "reject_once"}}})
		var out struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		_ = json.Unmarshal(res, &out)
		if out.Outcome.OptionID != "allow" {
			f.notify(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "failed"})
			f.say("denied")
			f.reply(id, map[string]any{"stopReason": "end_turn"})
			return
		}
		path := filepath.Join(f.cwd, "note.txt")
		werr := f.call("fs/write_text_file", map[string]any{"sessionId": "s1", "path": path, "content": "hello\nworld\n"})
		rd := f.call("fs/read_text_file", map[string]any{"sessionId": "s1", "path": path, "line": 2, "limit": 1})
		bad := f.call("fs/read_text_file", map[string]any{"sessionId": "s1", "path": "/etc/passwd"})
		term := f.call("terminal/create", map[string]any{"sessionId": "s1", "command": "sh", "args": []string{"-c", "echo out-$((40+2))"}})
		var tr struct {
			TerminalID string `json:"terminalId"`
		}
		_ = json.Unmarshal(term, &tr)
		f.call("terminal/wait_for_exit", map[string]any{"sessionId": "s1", "terminalId": tr.TerminalID})
		f.notify(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed", "content": []map[string]any{
			{"type": "terminal", "terminalId": tr.TerminalID},
			{"type": "diff", "path": path, "oldText": nil, "newText": "hello\nworld\n"}}})
		outp := f.call("terminal/output", map[string]any{"sessionId": "s1", "terminalId": tr.TerminalID})
		f.call("terminal/release", map[string]any{"sessionId": "s1", "terminalId": tr.TerminalID})
		f.notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t2", "title": "mcp__acorn__memory", "kind": "other", "status": "completed"})
		f.notify(map[string]any{"sessionUpdate": "usage_update", "used": 1234, "size": 200000})
		f.say(fmt.Sprintf("write=%s read=%s bad=%s out=%s", werr, rd, bad, outp))
		f.reply(id, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 10, "outputTokens": 5, "totalTokens": 15}})
	default:
		f.say("echo: ")
		f.say(text)
		f.say(fmt.Sprintf(" [model=%s effort=%s mode=%s sys=%s url=%s]", f.model, f.effort, f.mode, f.sysPromp, os.Getenv("ANTHROPIC_BASE_URL")))
		f.reply(id, map[string]any{"stopReason": "end_turn"})
	}
}
