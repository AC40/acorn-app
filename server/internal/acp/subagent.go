package acp

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/runtime"
)

const (
	maxSubagentSteps = 40
	maxSubagentText  = 8000
)

type SubagentUpdate struct {
	SessionID    string  `json:"sessionId"`
	Title        *string `json:"title"`
	Description  *string `json:"description"`
	Capabilities *struct {
		Cancel json.RawMessage `json:"cancel"`
	} `json:"capabilities"`
	State *struct {
		State      string `json:"state"`
		StopReason string `json:"stopReason"`
	} `json:"state"`
}

type SessionMessage struct {
	Sender    string         `json:"senderSessionId"`
	Recipient string         `json:"recipientSessionId"`
	Content   []ContentBlock `json:"content"`
}

type child struct {
	r         *Runtime
	agent     runtime.Subagent
	canCancel bool
	past      bool
}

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
	ev, past := c.eventLocked(), c.past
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

func (c *child) eventLocked() runtime.ToolCall {
	a := c.agent
	a.Steps = append([]runtime.SubagentStep{}, a.Steps...)
	status := "in_progress"
	switch a.State {
	case runtime.SubagentDone:
		status = "completed"
	case runtime.SubagentFailed, runtime.SubagentStopped:
		status = "failed"
	}
	return runtime.ToolCall{ID: a.ID, Title: a.Name, Kind: "think", Status: status, Output: a.Result, WholeAgent: &a}
}

func (r *Runtime) emitWork(ev runtime.Event) {
	r.mu.Lock()
	quiet := r.suppress || r.turn != nil && r.turn.hidden
	r.mu.Unlock()
	if !quiet {
		r.emit(ev)
	}
}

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
	ev := c.eventLocked()
	r.mu.Unlock()
	r.emitWork(ev)
}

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
		r.mergeToolLocked(f, kind == "tool_call")
		tc, past := r.tools[f.ToolCallID].ToolCall, c.past
		changed := c.stepLocked(tc)
		ev := c.eventLocked()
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

func (c *child) stepLocked(tc runtime.ToolCall) bool {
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

func (c *child) RequestPermission(ctx context.Context, req RequestPermissionRequest) RequestPermissionResponse {
	c.r.mu.Lock()
	name := c.agent.Name
	c.r.mu.Unlock()
	return c.r.requestPermission(ctx, req, name)
}

func (c *child) FS() *FSPolicy { return c.r.FS() }

func (c *child) Terminals() *Terminals { return c.r.Terminals() }

var _ runtime.WorkStopper = (*Runtime)(nil)

func (r *Runtime) CanStop(tc runtime.ToolCall) bool {
	if tc.WholeAgent != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		c := r.children[tc.WholeAgent.ID]
		return c != nil && c.canCancel
	}
	return tc.Kind == "execute" && tc.Server == ""
}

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
	if c.terminal != "" {
		return r.tellThenKill(ctx, command, func() error { return r.terms.Kill(c.terminal) })
	}
	p, err := findCommand(r.agent.cmd.Process.Pid, command, c.started)
	if err != nil {
		return err
	}
	return r.tellThenKill(ctx, command, func() error { return p.stop(ctx) })
}

func (r *Runtime) tellThenKill(ctx context.Context, command string, kill func() error) error {
	r.tellStopped(ctx, "command", command)
	return kill()
}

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
			return list[len(list)-1]
		}
	}
	return tc.Title
}
