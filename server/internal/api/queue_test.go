package api_test

import (
	"slices"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
)

func (h *harness) status(botID string) domain.BotStatus {
	h.t.Helper()
	var b domain.Bot
	h.do("GET", "/api/bots/"+botID, nil, 200, &b)
	return b.Status
}

func (h *harness) waitStatus(botID string, cond func(domain.BotStatus) bool) {
	h.t.Helper()
	h.until("the status of the bot", func() bool { return cond(h.status(botID)) })
}

func (h *harness) waitIdle(botID string) {
	h.t.Helper()
	h.waitStatus(botID, func(st domain.BotStatus) bool { return st.State == domain.StateIdle && st.CurrentTurnID == nil })
}

func (h *harness) waitPrompts(n int) {
	h.t.Helper()
	h.until("the prompts", func() bool {
		got := 0
		for _, r := range h.fake.Runtimes() {
			got += len(r.Prompts())
		}
		return got >= n
	})
}

type apiErr struct {
	Error struct{ Code, Message, Hint string } `json:"error"`
}

func TestQueueOverHTTP(t *testing.T) {
	t.Parallel()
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

	var edited domain.Item
	h.do("PATCH", base+"/queue/"+y.ID, map[string]any{"text": "Y2"}, 200, &edited)
	if domain.Deref(edited.Text) != "Y2" || edited.Status != domain.ItemQueued {
		t.Fatalf("edited %+v", edited)
	}
	h.do("PATCH", base+"/queue/"+y.ID, map[string]any{"text": ""}, 400, nil)

	var order struct{ Queue []string }
	h.do("PUT", base+"/queue", map[string]any{"itemIds": []string{z.ID, y.ID}}, 200, &order)
	if !slices.Equal(order.Queue, []string{z.ID, y.ID, x.ID}) {
		t.Fatalf("order %v", order.Queue)
	}

	var steer struct {
		Outcome string
		Item    domain.Item
	}
	h.do("POST", base+"/queue/"+y.ID+"/steer", nil, 200, &steer)
	if steer.Outcome != "steered" || steer.Item.Status != domain.ItemDone || steer.Item.TurnID == nil {
		t.Fatalf("steer %+v", steer)
	}
	var e apiErr
	h.do("PATCH", base+"/queue/"+y.ID, map[string]any{"text": "Y3"}, 409, &e)
	if e.Error.Code != "not_queued" || e.Error.Message != "Too late to change this message." {
		t.Fatalf("%+v", e)
	}
	h.do("POST", base+"/queue/"+y.ID+"/steer", nil, 409, nil)

	h.waitStatus(b.ID, func(st domain.BotStatus) bool {
		return slices.Equal(st.Queue, []string{x.ID}) && st.CurrentTurnID != nil
	})
	h.waitPrompts(2)
	h.do("POST", "/api/threads/"+b.ThreadID+"/cancel", nil, 200, nil)
}

func TestDeliverSteerOnNewMessage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.WaitForSteer)
	h.fake.Steerable = true
	b := h.createBot("Del", nil)
	base := "/api/threads/" + b.ThreadID
	h.do("POST", base+"/messages", map[string]any{"text": "task"}, 201, nil)
	h.waitStatus(b.ID, func(st domain.BotStatus) bool { return st.CanSteer })
	h.waitPrompts(1)
	var it domain.Item
	h.do("POST", base+"/messages", map[string]any{"text": "faster", "deliver": "steer"}, 201, &it)
	if it.Status != domain.ItemDone || it.TurnID == nil {
		t.Fatalf("steered message %+v", it)
	}
	h.waitIdle(b.ID)
}

func TestInterruptOfAnOlderAppSendsNormally(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	h := newHarness(t, fakeruntime.Gate(release))
	b := h.createBot("Old", nil)
	base := "/api/threads/" + b.ThreadID
	h.do("POST", base+"/messages", map[string]any{"text": "long task"}, 201, nil)
	h.waitPrompts(1)
	turn := h.status(b.ID).CurrentTurnID

	var queued, now domain.Item
	h.do("POST", base+"/messages", map[string]any{"text": "first", "deliver": "queue"}, 201, &queued)
	h.do("POST", base+"/messages", map[string]any{"text": "second", "deliver": "now"}, 201, &now)
	var e apiErr
	h.do("POST", base+"/queue/"+now.ID+"/send-now", nil, 404, &e)
	if e.Error.Message == "" {
		t.Fatal("the older app has no error to show")
	}
	st := h.status(b.ID)
	if turn == nil || st.CurrentTurnID == nil || *st.CurrentTurnID != *turn || !slices.Equal(st.Queue, []string{queued.ID, now.ID}) {
		t.Fatalf("turn %v, status %+v", turn, st)
	}

	close(release)
	h.waitItems(b.ThreadID, func(items []domain.Item) bool {
		answered := 0
		for _, it := range items {
			if (it.ID == queued.ID || it.ID == now.ID) && it.Status == domain.ItemDone && it.TurnID != nil {
				answered++
			}
		}
		return answered == 2
	})
	h.waitIdle(b.ID)
}

func TestAMessageReachesARunningTaskThatCannotBeSteered(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.WaitForCancel)
	b := h.createBot("Tas", nil)
	var task domain.Task
	h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "Compare train prices"}, 201, &task)
	h.waitPrompts(1)
	h.do("POST", "/api/threads/"+task.ThreadID+"/messages", map[string]any{"text": "only to Kiel"}, 201, nil)
	h.waitPrompts(2)
	h.do("POST", "/api/threads/"+task.ThreadID+"/cancel", nil, 200, nil)
}

func TestSteerRefusedOverHTTP(t *testing.T) {
	t.Parallel()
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
