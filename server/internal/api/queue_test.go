package api_test

import (
	"slices"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
)

func (h *harness) status(botID string) domain.BotStatus {
	h.t.Helper()
	var b domain.Bot
	h.do("GET", "/api/bots/"+botID, nil, 200, &b)
	return b.Status
}

func (h *harness) waitStatus(botID string, cond func(domain.BotStatus) bool) domain.BotStatus {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st := h.status(botID)
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("status %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitPrompts waits until the brains got n prompts in all.
func waitPrompts(t *testing.T, h *harness, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := 0
		for _, r := range h.fake.Runtimes() {
			got += len(r.Prompts())
		}
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d prompts, want %d", got, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type apiErr struct {
	Error struct{ Code, Message string } `json:"error"`
}

func TestQueueOverHTTP(t *testing.T) {
	h := newHarness(t, fakeruntime.WaitForSteer)
	h.fake.Steerable = true
	b := h.createBot("Que", nil)
	base := "/api/threads/" + b.ThreadID
	h.do("POST", base+"/messages", map[string]any{"text": "long task"}, 201, nil)
	h.waitStatus(b.ID, func(st domain.BotStatus) bool { return st.CanSteer })

	var x, y, z domain.Item
	h.do("POST", base+"/messages", map[string]any{"text": "X"}, 201, &x)
	h.do("POST", base+"/messages", map[string]any{"text": "Y"}, 201, &y)
	h.do("POST", base+"/messages", map[string]any{"text": "Z"}, 201, &z)
	if st := h.status(b.ID); !slices.Equal(st.Queue, []string{x.ID, y.ID, z.ID}) {
		t.Fatalf("queue %v", st.Queue)
	}

	// Edit.
	var edited domain.Item
	h.do("PATCH", base+"/queue/"+y.ID, map[string]any{"text": "Y2"}, 200, &edited)
	if domain.Deref(edited.Text) != "Y2" || edited.Status != domain.ItemQueued {
		t.Fatalf("edited %+v", edited)
	}
	h.do("PATCH", base+"/queue/"+y.ID, map[string]any{"text": ""}, 400, nil)

	// Reorder.
	var order struct{ Queue []string }
	h.do("PUT", base+"/queue", map[string]any{"itemIds": []string{z.ID, y.ID}}, 200, &order)
	if !slices.Equal(order.Queue, []string{z.ID, y.ID, x.ID}) {
		t.Fatalf("order %v", order.Queue)
	}

	// Steer Y into the running turn.
	var steer struct {
		Outcome string
		Item    domain.Item
	}
	h.do("POST", base+"/queue/"+y.ID+"/steer", nil, 200, &steer)
	if steer.Outcome != "steered" || steer.Item.Status != domain.ItemDone || steer.Item.TurnID == nil {
		t.Fatalf("steer %+v", steer)
	}
	// Too late to edit or steer it again.
	var e apiErr
	h.do("PATCH", base+"/queue/"+y.ID, map[string]any{"text": "Y3"}, 409, &e)
	if e.Error.Code != "not_queued" || e.Error.Message != "Too late to change this message." {
		t.Fatalf("%+v", e)
	}
	h.do("POST", base+"/queue/"+y.ID+"/steer", nil, 409, nil)

	// The steered turn ends; Z runs (it waits for a steer); send X now.
	h.waitStatus(b.ID, func(st domain.BotStatus) bool {
		return slices.Equal(st.Queue, []string{x.ID}) && st.CurrentTurnID != nil
	})
	// Z's prompt has reached the brain, so the stop is not lost before it.
	waitPrompts(t, h, 2)
	var now struct{ Stopped bool }
	h.do("POST", base+"/queue/"+x.ID+"/send-now", nil, 200, &now)
	if !now.Stopped {
		t.Fatal("send now did not stop the turn")
	}
	h.waitItems(b.ThreadID, func(items []domain.Item) bool {
		for _, it := range items {
			if it.ID == x.ID && it.Status == domain.ItemDone {
				return true
			}
		}
		return false
	})
	h.do("POST", "/api/threads/"+b.ThreadID+"/cancel", nil, 200, nil)
}

func TestDeliverSteerOnNewMessage(t *testing.T) {
	h := newHarness(t, fakeruntime.WaitForSteer)
	h.fake.Steerable = true
	b := h.createBot("Del", nil)
	base := "/api/threads/" + b.ThreadID
	h.do("POST", base+"/messages", map[string]any{"text": "task"}, 201, nil)
	h.waitStatus(b.ID, func(st domain.BotStatus) bool { return st.CanSteer })
	var it domain.Item
	h.do("POST", base+"/messages", map[string]any{"text": "faster", "deliver": "steer"}, 201, &it)
	if it.Status != domain.ItemDone || it.TurnID == nil {
		t.Fatalf("steered message %+v", it)
	}
	h.do("POST", base+"/messages", map[string]any{"text": "x", "deliver": "later"}, 400, nil)
	h.waitStatus(b.ID, func(st domain.BotStatus) bool { return st.State == domain.StateIdle && st.CurrentTurnID == nil })
}

func TestSteerRefusedOverHTTP(t *testing.T) {
	h := newHarness(t, fakeruntime.WaitForCancel)
	b := h.createBot("Nos", nil)
	base := "/api/threads/" + b.ThreadID
	h.do("POST", base+"/messages", map[string]any{"text": "task"}, 201, nil)
	h.waitStatus(b.ID, func(st domain.BotStatus) bool { return st.CurrentTurnID != nil })
	var it domain.Item
	h.do("POST", base+"/messages", map[string]any{"text": "hi"}, 201, &it)
	var e apiErr
	h.do("POST", base+"/queue/"+it.ID+"/steer", nil, 409, &e)
	if e.Error.Code != "cannot_steer" && e.Error.Code != "steer_not_ready" {
		t.Fatalf("%+v", e)
	}
	h.do("POST", base+"/cancel", nil, 200, nil)
}
