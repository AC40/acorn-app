package acp

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/runtime"
)

// An agent that knows the client capability "subagents" (claude-agent-acp,
// codex-acp) runs each subagent as a session of its own: "subagent_update" on
// the parent session tells that it is there and what state it is in, and its
// messages, tool calls and permission requests carry its session id. Acorn
// shows it as one tool call of the parent with the subagent's steps in it.

const (
	maxSubagentSteps = 40
	maxSubagentText  = 8000
)

// SubagentUpdate is the subagent_update notification: absent fields are
// unchanged.
type SubagentUpdate struct {
	SessionID    string  `json:"sessionId"`
	Title        *string `json:"title"`
	Description  *string `json:"description"`
	Capabilities *struct {
		Cancel json.RawMessage `json:"cancel"`
	} `json:"capabilities"`
	State *struct {
		State      string `json:"state"` // running | idle
		StopReason string `json:"stopReason"`
	} `json:"state"`
}

// SessionMessage is a message between two sessions of an agent.
type SessionMessage struct {
	Sender    string         `json:"senderSessionId"`
	Recipient string         `json:"recipientSessionId"`
	Content   []ContentBlock `json:"content"`
}

// child is one subagent. It handles what the agent sends for its session.
// The fields are guarded by r.mu.
//
// Ended ones stay too: an agent can give an old subagent more work, and then
// sends only what changed.
type child struct {
	r         *Runtime
	agent     runtime.Subagent
	canCancel bool
	// past: known from replayed history only. The agent repeats the end of
	// such a subagent in the next turn; it is not part of that turn unless it
	// gets new work.
	past bool
}

// subagentUpdate handles a subagent_update on the session of parent ("" = the
// bot's own).
func (r *Runtime) subagentUpdate(parent string, raw json.RawMessage) {
	var u SubagentUpdate
	if json.Unmarshal(raw, &u) != nil || u.SessionID == "" || u.SessionID == r.sessionID {
		return
	}
	r.mu.Lock()
	c := r.children[u.SessionID]
	if c == nil {
		c = &child{r: r, agent: runtime.Subagent{ID: u.SessionID, Parent: parent, Name: "Subagent"}}
		r.children[u.SessionID] = c
		r.agent.Register(u.SessionID, c)
	}
	if u.Title != nil && strings.TrimSpace(*u.Title) != "" {
		c.agent.Name = cut(strings.TrimSpace(*u.Title), 200)
	}
	if u.Description != nil {
		c.agent.Type = cut(strings.TrimSpace(*u.Description), 200)
	}
	if u.Capabilities != nil {
		c.canCancel = supported(u.Capabilities.Cancel)
	}
	if s := u.State; s != nil {
		if s.State == "idle" {
			c.agent.State = endState(s.StopReason)
		} else {
			if c.agent.State != "" && c.agent.State != runtime.SubagentRunning {
				// It gets more work: a new stretch, not more of the old one.
				c.agent.Steps, c.agent.StepCount, c.agent.Prompt, c.agent.Result = nil, 0, "", ""
			}
			c.agent.State = runtime.SubagentRunning
		}
	}
	if c.agent.State == "" {
		c.agent.State = runtime.SubagentRunning
	}
	if r.suppress {
		c.past = true
	} else if u.State != nil && c.agent.State == runtime.SubagentRunning {
		c.past = false
	}
	ev, past := c.event(), c.past
	r.mu.Unlock()
	if !past {
		r.emitWork(ev)
	}
}

func endState(stopReason string) string {
	switch stopReason {
	case runtime.StopCancelled:
		return runtime.SubagentStopped
	case runtime.StopRefusal, runtime.StopMaxTokens, runtime.StopMaxTurnRequests, "error", "failed":
		return runtime.SubagentFailed
	}
	return runtime.SubagentDone
}

// event is the tool call that stands for the subagent. Call with r.mu held.
func (c *child) event() runtime.ToolCall {
	a := c.agent
	a.Steps = append([]runtime.SubagentStep{}, a.Steps...)
	status := "in_progress"
	switch a.State {
	case runtime.SubagentDone:
		status = "completed"
	case runtime.SubagentFailed, runtime.SubagentStopped:
		status = "failed"
	}
	return runtime.ToolCall{ID: a.ID, Title: a.Name, Kind: "think", Status: status, Output: a.Result, Agent: &a}
}

// emitWork passes an event on, unless history replays or a hidden turn runs.
func (r *Runtime) emitWork(ev runtime.Event) {
	r.mu.Lock()
	quiet := r.suppress || r.turn != nil && r.turn.hidden
	r.mu.Unlock()
	if !quiet {
		r.emit(ev)
	}
}

// sessionMessage keeps what a subagent was asked and what it answered. Both
// sessions report the same message.
func (r *Runtime) sessionMessage(raw json.RawMessage) {
	var m SessionMessage
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	var parts []string
	for _, b := range m.Content {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	text := cut(strings.TrimSpace(strings.Join(parts, "\n")), maxSubagentText)
	if text == "" {
		return
	}
	r.mu.Lock()
	var c *child
	if to := r.children[m.Recipient]; to != nil && m.Sender == firstNonEmpty(to.agent.Parent, r.sessionID) {
		if to.agent.Prompt == "" {
			c, to.agent.Prompt = to, text
		}
	} else if from := r.children[m.Sender]; from != nil && m.Recipient == firstNonEmpty(from.agent.Parent, r.sessionID) {
		if from.agent.Result != text {
			c, from.agent.Result = from, text
		}
	}
	if c == nil || c.past {
		r.mu.Unlock()
		return
	}
	ev := c.event()
	r.mu.Unlock()
	r.emitWork(ev)
}

// OnUpdate implements SessionHandler. What a subagent writes and thinks is
// not shown: its answer comes as a session message. Its token use is part of
// the turn's own report.
func (c *child) OnUpdate(kind string, raw json.RawMessage) {
	switch kind {
	case "subagent_update":
		c.r.subagentUpdate(c.agent.ID, raw)
	case "session_message":
		c.r.sessionMessage(raw)
	case "tool_call", "tool_call_update":
		var f ToolCallFields
		if json.Unmarshal(raw, &f) != nil || f.ToolCallID == "" {
			return
		}
		r := c.r
		r.mu.Lock()
		if r.suppress {
			r.mu.Unlock()
			return
		}
		r.mergeTool(f, kind == "tool_call")
		tc, past := r.tools[f.ToolCallID].ToolCall, c.past
		changed := c.step(tc)
		ev := c.event()
		r.mu.Unlock()
		if past {
			return
		}
		r.emitWork(runtime.SubagentCall{Call: tc})
		if changed {
			r.emitWork(ev)
		}
	}
}

// step notes a tool call of the subagent and reports whether what is shown
// changed. Call with r.mu held.
func (c *child) step(tc runtime.ToolCall) bool {
	s := runtime.SubagentStep{ID: tc.ID, Title: cut(firstNonEmpty(tc.Title, tc.Tool, "Tool"), 200), Kind: tc.Kind, Status: tc.Status}
	for i := range c.agent.Steps {
		if c.agent.Steps[i].ID == s.ID {
			changed := c.agent.Steps[i] != s
			c.agent.Steps[i] = s
			return changed
		}
	}
	c.agent.StepCount++
	c.agent.Steps = append(c.agent.Steps, s)
	if n := len(c.agent.Steps); n > maxSubagentSteps {
		c.agent.Steps = append([]runtime.SubagentStep(nil), c.agent.Steps[n-maxSubagentSteps:]...)
	}
	return true
}

// RequestPermission implements SessionHandler: the same rules as for the bot.
func (c *child) RequestPermission(ctx context.Context, req RequestPermissionRequest) RequestPermissionResponse {
	c.r.mu.Lock()
	name := c.agent.Name
	c.r.mu.Unlock()
	return c.r.requestPermission(ctx, req, name)
}

// FS implements SessionHandler.
func (c *child) FS() *FSPolicy { return c.r.FS() }

// Terminals implements SessionHandler.
func (c *child) Terminals() *Terminals { return c.r.Terminals() }

var _ runtime.WorkStopper = (*Runtime)(nil)

// CanStop implements runtime.WorkStopper.
func (r *Runtime) CanStop(tc runtime.ToolCall) bool {
	if tc.Agent != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		c := r.children[tc.Agent.ID]
		return c != nil && c.canCancel
	}
	return tc.Kind == "execute" && tc.Server == ""
}

// StopWork implements runtime.WorkStopper: a subagent gets session/cancel, a
// command has its processes ended (the protocol has no request for that).
func (r *Runtime) StopWork(ctx context.Context, id string) error {
	r.mu.Lock()
	kid := r.children[id]
	var c call
	if t := r.tools[id]; t != nil {
		c = *t
	}
	running := r.turn != nil && !r.turn.hidden
	r.mu.Unlock()
	if !running || r.agent == nil {
		return runtime.ErrNotRunning
	}
	if kid != nil {
		r.mu.Lock()
		state, can, name := kid.agent.State, kid.canCancel, kid.agent.Name
		r.mu.Unlock()
		if state != runtime.SubagentRunning {
			return runtime.ErrNotRunning
		}
		if !can {
			return runtime.ErrUnsupported
		}
		if err := r.agent.Notify("session/cancel", CancelNotification{SessionID: id}); err != nil {
			return err
		}
		r.tellStopped(ctx, "subagent", name)
		return nil
	}
	if c.ID == "" || c.finished() {
		return runtime.ErrNotRunning
	}
	if c.Kind != "execute" {
		return runtime.ErrUnsupported
	}
	command := commandOf(c.ToolCall)
	// First the note, then the end: the model reads the note with the result.
	if c.terminal != "" {
		r.tellStopped(ctx, "command", command)
		return r.terms.Kill(c.terminal)
	}
	p, err := findCommand(r.agent.cmd.Process.Pid, command, c.started)
	if err != nil {
		return err
	}
	r.tellStopped(ctx, "command", command)
	return p.stop(ctx)
}

// tellStopped lets the model know that the user ended the work, so that it
// does not take it for a failure and try again.
func (r *Runtime) tellStopped(ctx context.Context, what, name string) {
	if !r.CanSteer() {
		return
	}
	_ = r.Steer(ctx, []runtime.ContentBlock{{Type: "text", Text: "[System notice from Acorn: the user stopped the " + what + " " +
		quote(cut(name, 200)) + ". It did not fail. Do not start it again unless the user asks; go on with the rest.]"}})
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

func cut(s string, max int) string {
	if rs := []rune(s); len(rs) > max {
		return string(rs[:max-1]) + "…"
	}
	return s
}

// commandOf is the command line of an execute call.
func commandOf(tc runtime.ToolCall) string {
	var in struct {
		Command json.RawMessage `json:"command"`
		Cmd     json.RawMessage `json:"cmd"`
	}
	_ = json.Unmarshal(tc.Input, &in)
	for _, raw := range []json.RawMessage{in.Command, in.Cmd} {
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
		var list []string
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			return list[len(list)-1] // ["bash", "-lc", "the command"]
		}
	}
	return tc.Title
}
