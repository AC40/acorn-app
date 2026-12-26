package engine

import (
	"context"
	"errors"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// Commands and subagents that run inside a turn: how long they run, and
// stopping one of them while the turn goes on. (Background tasks have their
// own state and stop, see tasks.go.)

var (
	// ErrWorkEnded: it does not run any more.
	ErrWorkEnded = errors.New("this has ended already")
	// ErrCannotStopWork: only the whole turn can be stopped.
	ErrCannotStopWork = errors.New("this cannot be stopped by itself")
)

const stopWorkTimeout = 20 * time.Second

// callItemStatus is the item status of a tool call: one that the user stopped
// did not fail.
func callItemStatus(d domain.ToolCallData) domain.ItemStatus {
	if d.Ended() && (d.Stopped || d.Agent != nil && d.Agent.State == runtime.SubagentStopped) {
		return domain.ItemCancelled
	}
	return toolItemStatus(d.Status)
}

// timing fills in the subagent, the times and whether the call can be
// stopped. Call with h.mu held.
func (h *turnHost) timing(d *domain.ToolCallData, tc runtime.ToolCall) {
	now := h.a.e.cfg.Now()
	if tc.Agent != nil {
		agent := *tc.Agent // closeWork changes it
		d.Agent = &agent
	}
	if d.StartedAt == nil {
		d.StartedAt = &now
	}
	if d.Ended() {
		if d.EndedAt == nil {
			d.EndedAt = &now
		}
		d.CanStop = false
		return
	}
	d.EndedAt = nil
	h.a.mu.Lock()
	rt := h.a.rt
	h.a.mu.Unlock()
	if ws, ok := rt.(runtime.WorkStopper); ok {
		d.CanStop = ws.CanStop(runtime.ToolCall{ID: d.ToolCallID, Kind: d.Kind, Server: domain.Deref(d.Server), Agent: d.Agent})
	}
}

// restart counts the time of a call from now.
func (h *turnHost) restart(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.tools[id]
	if c == nil || c.item.Status != domain.ItemStreaming {
		return
	}
	now := h.a.e.cfg.Now()
	c.data.StartedAt = &now
	h.save(c)
}

// closeWork ends what still ran when the turn ended.
func closeWork(d *domain.ToolCallData, cancelled bool) {
	d.CanStop = false
	if d.EndedAt == nil {
		now := domain.Now()
		d.EndedAt = &now
	}
	if a := d.Agent; a != nil && a.State == runtime.SubagentRunning {
		a.State = runtime.SubagentDetached
		if cancelled {
			a.State = runtime.SubagentStopped
		}
	}
}

// stepData is what the approval rules need of a call that has no item.
func stepData(tc runtime.ToolCall) domain.ToolCallData {
	d := domain.ToolCallData{ToolCallID: tc.ID, Title: tc.Title, Kind: normalizeToolKind(tc), Status: tc.Status, Input: tc.Input,
		Locations: tc.Locations, Diff: tc.Diff}
	if tc.Server != "" {
		d.Server = domain.Ptr(tc.Server)
	}
	if tc.Tool != "" {
		d.Tool = domain.Ptr(tc.Tool)
	}
	if d.Title == "" {
		d.Title = tc.Tool
	}
	return d
}

// subagentCall follows a tool call of a subagent. It has no item, but what it
// reads counts for the safety check like a call of the bot. Call with h.mu held.
func (h *turnHost) subagentCall(ctx context.Context, tc runtime.ToolCall) {
	if h.tools[tc.ID] != nil {
		// The agent's hook was faster than its report and made an item.
		h.tool(ctx, tc)
		return
	}
	if h.steps == nil {
		h.steps = map[string]domain.ToolCallData{}
	}
	d := stepData(tc)
	h.steps[tc.ID] = d
	h.markTool(d, false)
}

// StopWork ends one running command or subagent of a turn; the turn goes on.
func (e *Engine) StopWork(ctx context.Context, itemID string) (domain.Item, error) {
	it, err := e.Store.Item(ctx, itemID)
	if err != nil {
		return it, err
	}
	if it.Kind != domain.KindToolCall {
		return it, ErrCannotStopWork
	}
	if it.Status != domain.ItemStreaming || it.TurnID == nil {
		return it, ErrWorkEnded
	}
	h, rt := e.turnOf(*it.TurnID)
	if h == nil {
		return it, ErrWorkEnded
	}
	ws, ok := rt.(runtime.WorkStopper)
	if !ok {
		return it, ErrCannotStopWork
	}
	id := h.mark(itemID, true)
	if id == "" {
		return it, ErrWorkEnded
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopWorkTimeout)
	defer cancel()
	if err := ws.StopWork(sctx, id); err != nil {
		h.mark(itemID, false)
		switch {
		case errors.Is(err, runtime.ErrNotRunning):
			err = ErrWorkEnded
		case errors.Is(err, runtime.ErrUnsupported):
			err = ErrCannotStopWork
		}
		return it, err
	}
	return e.Store.Item(ctx, itemID)
}

// mark notes on a running call that the user stopped it (so that its end does
// not read as a failure) and returns its id ("" = it does not run).
func (h *turnHost) mark(itemID string, stopped bool) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, c := range h.tools {
		if c.item.ID == itemID && c.item.Status == domain.ItemStreaming {
			c.data.Stopped = stopped
			h.save(c)
			return id
		}
	}
	return ""
}

// turnOf finds a running turn in any session: the chat, a group, a routine
// run beside the chat, a background task.
func (e *Engine) turnOf(turnID string) (*turnHost, runtime.Runtime) {
	e.mu.Lock()
	all := make([]*actor, 0, len(e.actors))
	for _, a := range e.actors {
		all = append(all, a)
	}
	e.mu.Unlock()
	for _, a := range all {
		a.mu.Lock()
		t := a.turn
		if t != nil && t.id == turnID {
			h, rt := t.host, t.rt
			a.mu.Unlock()
			return h, rt
		}
		a.mu.Unlock()
	}
	return nil, nil
}
