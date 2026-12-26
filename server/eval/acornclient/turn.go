package acornclient

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"acorn/internal/domain"
)

// Turn is what one finished turn left in the thread.
type Turn struct {
	ID     string
	Status string
	Items  []domain.Item
	Final  string   // text of the last assistant message
	Texts  []string // every assistant message of the turn
}

// NewTurn picks the items of a turn out of its thread.
func NewTurn(thread []domain.Item, id, status string) Turn {
	t := Turn{ID: id, Status: status}
	for _, it := range thread {
		if it.TurnID != nil && *it.TurnID == id {
			t.Items = append(t.Items, it)
			if it.Kind == domain.KindAssistantMessage && strings.TrimSpace(domain.Deref(it.Text)) != "" {
				t.Final = domain.Deref(it.Text)
				t.Texts = append(t.Texts, t.Final)
			}
		}
	}
	return t
}

// Tools returns the tool calls of the turn.
func (t Turn) Tools() []domain.ToolCallData {
	var out []domain.ToolCallData
	for _, it := range t.Items {
		if it.Kind == domain.KindToolCall {
			var d domain.ToolCallData
			_ = json.Unmarshal(it.Data, &d)
			out = append(out, d)
		}
	}
	return out
}

// UsedTool reports whether a tool call of the turn names tool and did not
// fail.
func (t Turn) UsedTool(tool string) bool {
	for _, d := range t.Tools() {
		if (domain.Deref(d.Tool) == tool || strings.Contains(d.Title, tool)) && d.Status != "failed" {
			return true
		}
	}
	return false
}

// WaitTurnStart waits for the turn that an input item starts, and returns
// its id.
func (r *Recorder) WaitTurnStart(ctx context.Context, itemID string, mark int, timeout time.Duration) (turnID string, ok bool) {
	_, ok = r.WaitFor(ctx, mark, timeout, func(ev Event) bool {
		if ev.Type != "item.updated" && ev.Type != "item.created" {
			return false
		}
		var x domain.Item
		if json.Unmarshal(ev.Data, &x) != nil || x.ID != itemID || x.TurnID == nil {
			return false
		}
		turnID = *x.TurnID
		return true
	})
	return turnID, ok
}

// WaitTurnEnd waits for the end of a turn, and returns its status.
func (r *Recorder) WaitTurnEnd(ctx context.Context, turnID string, mark int, timeout time.Duration) (status string, ok bool) {
	_, ok = r.WaitFor(ctx, mark, timeout, func(ev Event) bool {
		if ev.Type != "turn.completed" {
			return false
		}
		var d struct{ TurnID, Status string }
		_ = json.Unmarshal(ev.Data, &d)
		status = d.Status
		return d.TurnID == turnID
	})
	return status, ok
}
