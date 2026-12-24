package api_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

func TestTurnRoutes(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	h := newHarness(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if fail.Load() {
			return runtime.TurnResult{}, errors.New("boom")
		}
		return fakeruntime.Echo(ctx, r, req)
	})
	b := h.createBot("Ada", nil)
	h.do("POST", "/api/bots/"+b.ID+"/session/fresh", nil, 409, nil)
	h.do("POST", "/api/bots/"+b.ID+"/session/compact", nil, 409, nil)
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "hi"}, 201, nil)
	items := h.waitItems(b.ThreadID, hasKind(domain.KindError, 1))
	id := items[len(items)-1].ID
	h.do("POST", "/api/items/"+id+"/recovery", map[string]any{"auto": true}, 409, nil) // no reset time
	h.do("POST", "/api/items/"+id+"/recovery", map[string]any{}, 400, nil)
	h.do("POST", "/api/items/nope/retry", nil, 404, nil)
	h.do("POST", "/api/items/"+items[0].ID+"/retry", nil, 409, nil)
	fail.Store(false)
	h.do("POST", "/api/items/"+id+"/retry", nil, 200, nil)
	h.do("POST", "/api/items/"+id+"/retry", nil, 409, nil)
	h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))
	time.Sleep(50 * time.Millisecond)

	h.do("POST", "/api/bots/"+b.ID+"/session/fresh", nil, 200, nil)
	h.do("POST", "/api/bots/"+b.ID+"/session/fresh/undo", nil, 204, nil)
	h.do("POST", "/api/bots/"+b.ID+"/session/fresh/undo", nil, 409, nil)
	h.do("POST", "/api/bots/"+b.ID+"/session/compact", nil, 202, nil)
	h.waitItems(b.ThreadID, func(l []domain.Item) bool {
		x := l[len(l)-1]
		return x.Kind == domain.KindCompaction && x.Status == domain.ItemDone
	})
	h.do("POST", "/api/bots/nope/session/compact", nil, 404, nil)
	h.do("POST", "/api/bots/"+b.ID+"/brain/preview", map[string]any{"brain": map[string]any{"kind": "acp", "agentId": "x"}}, 200, nil)
}

func TestFallbackSettings(t *testing.T) {
	h := newHarness(t, nil)
	fake := map[string]any{"kind": "acp", "agentId": "fake", "model": "small"}
	var s domain.TurnSettings
	h.do("GET", "/api/turn-settings", nil, 200, &s)
	if s.Fallback != nil || s.AutoResume {
		t.Fatalf("%+v", s)
	}
	h.do("PUT", "/api/turn-settings", map[string]any{"fallback": map[string]any{"kind": "acp", "agentId": "nope"}}, 409, nil)
	h.do("PUT", "/api/turn-settings", map[string]any{"fallback": fake, "autoResume": true}, 200, nil)
	h.do("GET", "/api/turn-settings", nil, 200, &s)
	if s.Fallback == nil || s.Fallback.Model != "small" || !s.AutoResume {
		t.Fatalf("%+v", s)
	}
	b := h.createBot("Ada", map[string]any{"fallback": map[string]any{"mode": "own", "brain": fake}})
	if b.Fallback == nil || b.Fallback.Brain.Model != "small" {
		t.Fatalf("%+v", b.Fallback)
	}
	var c domain.Bot
	h.do("POST", "/api/bots/"+b.ID+"/duplicate", map[string]any{}, 201, &c)
	if c.Fallback == nil || c.Fallback.Mode != domain.FallbackOwn {
		t.Fatalf("copy %+v", c.Fallback)
	}
	h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"fallback": map[string]any{"mode": "own"}}, 400, nil)
	h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"fallback": map[string]any{"mode": "off"}}, 200, &b)
	if b.Fallback.Mode != domain.FallbackOff {
		t.Fatalf("%+v", b.Fallback)
	}
	b = domain.Bot{ID: b.ID}
	h.do("PATCH", "/api/bots/"+b.ID, map[string]any{"fallback": map[string]any{"mode": "default"}}, 200, &b)
	if b.Fallback != nil {
		t.Fatalf("%+v", b.Fallback)
	}
}

func TestSideRoutes(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	h.say(b, "hello")
	var got struct {
		Side *domain.SideChat `json:"side"`
		Item domain.Item      `json:"item"`
	}
	h.do("GET", "/api/bots/"+b.ID+"/side", nil, 200, &got)
	if got.Side != nil {
		t.Fatal("a side chat already")
	}
	h.do("POST", "/api/bots/"+b.ID+"/side", map[string]any{"text": " "}, 400, nil)
	h.do("POST", "/api/bots/"+b.ID+"/side", map[string]any{"text": "a question"}, 201, &got)
	th := got.Side.ThreadID
	h.waitItems(th, hasKind(domain.KindTurnSummary, 1))
	h.do("POST", "/api/threads/"+th+"/messages", map[string]any{"text": "more"}, 201, nil)
	h.waitItems(th, hasKind(domain.KindTurnSummary, 2))
	h.do("POST", "/api/threads/"+th+"/cancel", nil, 200, nil)
	h.do("POST", "/api/threads/"+th+"/read", map[string]any{"seq": 2}, 204, nil)
	h.do("DELETE", "/api/threads/"+th+"/queue/nope", nil, 409, nil)
	time.Sleep(50 * time.Millisecond)
	h.do("POST", "/api/side/"+got.Side.ID+"/move", nil, 200, nil)
	h.do("GET", "/api/threads/"+th+"/items", nil, 404, nil)
	items := h.waitItems(b.ThreadID, hasKind(domain.KindUserMessage, 3))
	if last := items[len(items)-1]; !strings.Contains(string(last.Data), got.Side.ID) {
		t.Fatalf("not marked: %s", last.Data)
	}
	h.do("POST", "/api/bots/"+b.ID+"/side", map[string]any{"text": "again"}, 201, &got)
	h.do("DELETE", "/api/side/"+got.Side.ID, nil, 204, nil)
	h.do("DELETE", "/api/side/"+got.Side.ID, nil, 404, nil)
}
