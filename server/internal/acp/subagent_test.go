package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"acorn/internal/runtime"
)

func (f *fakeAgent) on(session string, update map[string]any) {
	f.send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": session, "update": update}})
}

// subagents plays an agent with a subagent that has a subagent of its own.
func (f *fakeAgent) subagents(id json.RawMessage, text string) {
	msg := func(on, from, to, s string) {
		f.on(on, map[string]any{"sessionUpdate": "session_message", "messageId": "m", "senderSessionId": from, "recipientSessionId": to,
			"content": []map[string]any{{"type": "text", "text": s}}})
	}
	running := map[string]any{"state": "running"}
	f.on("s1", map[string]any{"sessionUpdate": "subagent_update", "sessionId": "kid1", "title": "Look it up", "description": "general-purpose",
		"capabilities": map[string]any{"cancel": map[string]any{}}, "state": running})
	msg("s1", "s1", "kid1", "Find the file.")
	msg("kid1", "s1", "kid1", "Find the file.")
	f.on("kid1", map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "KID TALKS"}})
	f.on("kid1", map[string]any{"sessionUpdate": "usage_update", "used": 999999, "size": 1})
	f.on("kid1", map[string]any{"sessionUpdate": "tool_call", "toolCallId": "k1", "title": "ls", "kind": "execute", "status": "pending", "rawInput": map[string]any{"command": "ls"}})
	res := f.call("session/request_permission", map[string]any{"sessionId": "kid1", "toolCall": map[string]any{"toolCallId": "k1"},
		"options": []map[string]any{{"optionId": "allow", "name": "Allow", "kind": "allow_once"}, {"optionId": "deny", "name": "Deny", "kind": "reject_once"}}})
	if !strings.Contains(string(res), `"allow"`) {
		f.say("kid was refused")
	}
	f.on("kid1", map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "k1", "status": "completed"})
	f.on("kid1", map[string]any{"sessionUpdate": "subagent_update", "sessionId": "kid2", "title": "Deeper", "state": running})
	f.on("kid1", map[string]any{"sessionUpdate": "subagent_update", "sessionId": "kid2", "state": map[string]any{"state": "idle", "stopReason": "refusal"}})
	stop := "end_turn"
	if strings.Contains(text, "WAIT") {
		select {
		case <-f.kidCancel:
			stop = "cancelled"
		case <-time.After(10 * time.Second):
		}
	} else {
		msg("s1", "kid1", "s1", "Here it is.")
	}
	f.on("s1", map[string]any{"sessionUpdate": "subagent_update", "sessionId": "kid1", "state": map[string]any{"state": "idle", "stopReason": stop}})
	f.say("parent done")
	f.reply(id, map[string]any{"stopReason": "end_turn"})
}

// shell runs a command itself, as Claude Code does: wrapped and quoted.
func (f *fakeAgent) shell(id json.RawMessage) {
	command := `echo "it's on" && sleep 30; echo end`
	f.notify(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "sh1", "title": command, "kind": "execute", "status": "pending",
		"rawInput": map[string]any{"command": command}})
	quoted := "'" + strings.ReplaceAll(command, "'", `'"'"'`) + "'"
	err := exec.Command("/bin/bash", "-c", "shopt -u extglob; eval "+quoted+" < /dev/null && pwd -P >/dev/null").Run()
	status := "completed"
	if err != nil {
		status = "failed"
	}
	f.notify(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "sh1", "status": status})
	f.say("shell over")
	f.reply(id, map[string]any{"stopReason": "end_turn"})
}

func agentCalls(h *recHost, id string) []runtime.ToolCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []runtime.ToolCall
	for _, e := range h.events {
		if tc, ok := e.(runtime.ToolCall); ok && tc.ID == id {
			out = append(out, tc)
		}
	}
	return out
}

func openWithKids(t *testing.T) (*Runtime, *recHost) {
	t.Helper()
	h := &recHost{decide: func(runtime.PermissionRequest) string { return "allow" }}
	r := New(runtime.Brain{Kind: "acp", AgentID: "fake"}, Options{AgentID: "fake", Command: fakeCommand(t)})
	if _, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir()}, h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, h
}

func say(s string) runtime.PromptRequest {
	return runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: s}}}
}

func TestSubagents(t *testing.T) {
	r, h := openWithKids(t)
	res, err := r.Prompt(context.Background(), say("SUBAGENT"))
	if err != nil || res.FinalText != "parent done" {
		t.Fatalf("%v %+v", err, res)
	}
	calls := agentCalls(h, "kid1")
	if len(calls) == 0 {
		t.Fatal("the subagent is not shown")
	}
	first, last := calls[0], calls[len(calls)-1]
	if first.Status != "in_progress" || first.Agent.State != runtime.SubagentRunning {
		t.Fatalf("%+v %+v", first, first.Agent)
	}
	a := last.Agent
	if last.Status != "completed" || last.Title != "Look it up" || last.Output != "Here it is." || a.State != runtime.SubagentDone ||
		a.Type != "general-purpose" || a.Prompt != "Find the file." || a.StepCount != 1 || a.Steps[0].Title != "ls" || a.Steps[0].Status != "completed" {
		t.Fatalf("%+v %+v", last, a)
	}
	if n := agentCalls(h, "k1"); len(n) != 0 {
		t.Fatalf("a step of a subagent is not a call of the bot: %+v", n)
	}
	h.mu.Lock()
	var step runtime.ToolCall
	for _, e := range h.events {
		if c, ok := e.(runtime.SubagentCall); ok && c.Call.ID == "k1" {
			step = c.Call
		}
	}
	h.mu.Unlock()
	if step.Status != "completed" || step.Kind != "execute" || !strings.Contains(string(step.Input), `"ls"`) {
		t.Fatalf("the safety check does not see the whole call: %+v", step)
	}
	kid2 := agentCalls(h, "kid2")
	if len(kid2) == 0 || kid2[len(kid2)-1].Agent.Parent != "kid1" || kid2[len(kid2)-1].Status != "failed" {
		t.Fatalf("%+v", kid2)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.perms) != 1 || h.perms[0].Subagent != "Look it up" || h.perms[0].ToolCall.Title != "ls" {
		t.Fatalf("%+v", h.perms)
	}
	for _, e := range h.events {
		if u, ok := e.(runtime.Usage); ok && u.ContextTokens == 999999 {
			t.Fatal("a subagent's context is not the bot's")
		}
	}
}

func TestStopSubagent(t *testing.T) {
	r, h := openWithKids(t)
	done := make(chan runtime.TurnResult, 1)
	go func() { res, _ := r.Prompt(context.Background(), say("SUBAGENT WAIT")); done <- res }()
	for i := 0; len(agentCalls(h, "kid2")) < 2; i++ {
		if i > 200 {
			t.Fatal("no subagent")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !r.CanStop(runtime.ToolCall{Agent: &runtime.Subagent{ID: "kid1"}}) || r.CanStop(runtime.ToolCall{Agent: &runtime.Subagent{ID: "kid2"}}) {
		t.Fatal("only what says it can be cancelled can be stopped")
	}
	if err := r.StopWork(context.Background(), "kid2"); !errors.Is(err, runtime.ErrNotRunning) {
		t.Fatal(err)
	}
	if err := r.StopWork(context.Background(), "kid1"); err != nil {
		t.Fatal(err)
	}
	if res := <-done; res.StopReason != runtime.StopEndTurn || res.FinalText != "parent done" {
		t.Fatalf("the turn goes on: %+v", res)
	}
	calls := agentCalls(h, "kid1")
	if s := calls[len(calls)-1].Agent.State; s != runtime.SubagentStopped {
		t.Fatal(s)
	}
	if err := r.StopWork(context.Background(), "kid1"); !errors.Is(err, runtime.ErrNotRunning) {
		t.Fatal(err)
	}
}

func TestStopCommand(t *testing.T) {
	r, h := openWithKids(t)
	done := make(chan runtime.TurnResult, 1)
	start := time.Now()
	go func() { res, _ := r.Prompt(context.Background(), say("SHELL")); done <- res }()
	// Right after the call its shell may not be there yet.
	var err error
	for range 100 {
		if err = r.StopWork(context.Background(), "sh1"); err == nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if res := <-done; res.FinalText != "shell over" || time.Since(start) > 15*time.Second {
		t.Fatalf("%+v after %v", res, time.Since(start))
	}
	calls := agentCalls(h, "sh1")
	if s := calls[len(calls)-1].Status; s != "failed" {
		t.Fatal(s)
	}
}

func TestShellScript(t *testing.T) {
	for want, args := range map[string][]string{
		"ls -l":        {"/bin/bash", "-lc", "ls -l"},
		"ls":           {"sh", "-e", "-c", "ls"},
		"a b":          {"-zsh", "-c", "a", "b"},
		"":             {"/usr/bin/node", "-c", "ls -l"}, // never the agent itself
		"echo \"hi\" ": {"bash", "--norc", "-c", "echo \"hi\" "},
	} {
		if got := shellScript(args); got != want {
			t.Errorf("%q: %q", args, got)
		}
	}
	if shellScript([]string{"bash", "script.sh", "-c"}) != "" || shellScript([]string{"bash"}) != "" {
		t.Error("a script file is no command")
	}
}

// Only what the agent started after the call can be meant.
func TestFindCommand(t *testing.T) {
	now := time.Now()
	list := []process{
		{pid: 10, ppid: 1, args: []string{"node", "agent", "sleep 5"}, started: now.Add(-time.Hour)},
		{pid: 11, ppid: 10, args: []string{"bash", "-c", "sleep 5"}, started: now.Add(-time.Minute)}, // an earlier one
		{pid: 12, ppid: 10, args: []string{"bash", "-c", "eval 'sleep 5' < /dev/null"}, started: now.Add(time.Second)},
		{pid: 13, ppid: 12, args: []string{"sleep", "5"}, started: now.Add(time.Second)},
		{pid: 14, ppid: 1, args: []string{"bash", "-c", "sleep 5"}, started: now}, // somebody else's
		{pid: 15, ppid: 10, args: []string{"bash", "-c", "sleep 5"}, started: now.Add(20 * time.Second)},
	}
	old := processes
	processes = func() ([]process, error) { return list, nil }
	defer func() { processes = old }()
	p, err := findCommand(10, "sleep 5", now)
	if err != nil || p.pid != 12 || len(p.tree) != 2 || p.tree[1].pid != 13 {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := findCommand(10, "sleep 6", now); !errors.Is(err, runtime.ErrNotRunning) {
		t.Fatal(err)
	}
	if _, err := findCommand(10, "; &&", now); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatal(err)
	}
}

func TestElapsed(t *testing.T) {
	for s, want := range map[string]time.Duration{"00:05": 5 * time.Second, "01:02:03": time.Hour + 2*time.Minute + 3*time.Second, "2-00:00:01": 48*time.Hour + time.Second} {
		if got := elapsed(s); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

func TestCommandOf(t *testing.T) {
	for in, want := range map[string]string{`{"command":"ls -l"}`: "ls -l", `{"command":["bash","-lc","make all"]}`: "make all", `{"cmd":"x"}`: "x", `{}`: "Title"} {
		if got := commandOf(runtime.ToolCall{Title: "Title", Input: json.RawMessage(in)}); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

// After a restart the agent replays old subagents and repeats their end in
// the next turn. They are not part of that turn.
func TestReplayedSubagentStaysSilent(t *testing.T) {
	r, h := openWithKids(t)
	update := func(state string) {
		r.subagentUpdate("", json.RawMessage(`{"sessionId":"old","title":"Old","state":{"state":"`+state+`"}}`))
	}
	setQuiet := func(on bool) { r.mu.Lock(); r.suppress = on; r.mu.Unlock() }
	setQuiet(true)
	update("running")
	r.children["old"].OnUpdate("tool_call", json.RawMessage(`{"toolCallId":"c1","title":"cat big","kind":"execute","status":"completed"}`))
	update("idle")
	setQuiet(false)
	if ids := keptCalls(r); len(ids) != 0 {
		t.Errorf("tool calls of the past are kept: %v", ids)
	}
	update("idle")
	if got := agentCalls(h, "old"); len(got) != 0 {
		t.Fatalf("shown again: %+v", got)
	}
	update("running") // it gets new work
	if got := agentCalls(h, "old"); len(got) != 1 || got[0].Agent.State != runtime.SubagentRunning {
		t.Fatalf("%+v", got)
	}
}
