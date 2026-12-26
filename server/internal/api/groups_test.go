package api_test

import (
	"context"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

func TestGroupsAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Say("Lisbon sounds good")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	a := h.createBot("Ada", nil)
	b := h.createBot("Bob", nil)
	c := h.createBot("Cyd", nil)

	h.do("POST", "/api/groups", map[string]any{"memberIds": []string{a.ID}}, 400, nil)
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"memberIds": []string{a.ID, b.Handle}}, 201, &g)
	if g.Name != "Ada and Bob" || len(g.MemberIDs) != 2 || g.ThreadID == "" || g.MaxAnswers != 3 || g.Status.State != "idle" {
		t.Fatalf("group %+v", g)
	}
	var list []domain.Group
	h.do("GET", "/api/groups", nil, 200, &list)
	if len(list) != 1 || list[0].ID != g.ID {
		t.Fatalf("list %+v", list)
	}
	h.do("PATCH", "/api/groups/"+g.ID, map[string]any{"name": "Team"}, 200, &g)
	h.do("PATCH", "/api/groups/"+g.ID, map[string]any{"memberIds": []string{a.ID, b.ID, "@" + c.Handle}}, 200, &g)
	if g.Name != "Team" || len(g.MemberIDs) != 3 || g.MemberIDs[2] != c.ID {
		t.Fatalf("after edits %+v", g)
	}
	h.do("PATCH", "/api/groups/"+g.ID, map[string]any{"memberIds": []string{a.ID, b.ID}}, 200, &g)
	h.do("PATCH", "/api/groups/"+g.ID, map[string]any{"memberIds": []string{a.ID}}, 400, nil) // a group keeps two

	// Messages, items, search and read work on the group's thread.
	h.do("POST", "/api/threads/"+g.ThreadID+"/messages", map[string]any{"text": "@everyone plan the trip to Lisbon",
		"mentions": []map[string]any{{"kind": "bot", "id": "everyone", "label": "everyone"}}}, 201, nil)
	items := h.waitItems(g.ThreadID, hasKind(domain.KindTurnSummary, 2))
	var r searchRes
	h.do("GET", "/api/search?q=lisbon", nil, 200, &r)
	if len(r.Hits) != 3 {
		t.Fatalf("hits %+v", r.Hits)
	}
	for _, hit := range r.Hits {
		if domain.Deref(hit.GroupID) != g.ID || domain.Deref(hit.GroupName) != "Team" || hit.ThreadID != g.ThreadID {
			t.Fatalf("hit %+v", hit)
		}
	}
	h.do("GET", "/api/search?q=lisbon&groupId="+g.ID+"&kind=user_message", nil, 200, &r)
	if len(r.Hits) != 1 || r.Hits[0].BotID != "" {
		t.Fatalf("group search %+v", r.Hits)
	}
	h.do("GET", "/api/groups/"+g.ID, nil, 200, &g)
	if g.UnreadCount != 2 {
		t.Fatalf("unread %d", g.UnreadCount)
	}
	h.do("POST", "/api/threads/"+g.ThreadID+"/read", map[string]any{"seq": items[len(items)-1].Seq}, 204, nil)
	h.do("GET", "/api/groups/"+g.ID, nil, 200, &g)
	if g.UnreadCount != 0 {
		t.Fatalf("unread after read %d", g.UnreadCount)
	}
	var cancelled map[string]bool
	h.do("POST", "/api/threads/"+g.ThreadID+"/cancel", nil, 200, &cancelled)

	h.do("DELETE", "/api/groups/"+g.ID, nil, 204, nil)
	h.do("GET", "/api/groups/"+g.ID, nil, 404, nil)
	h.do("POST", "/api/threads/"+g.ThreadID+"/messages", map[string]any{"text": "hi"}, 404, nil)
	h.do("GET", "/api/bots/"+a.ID, nil, 200, nil)
}

func TestGroupQueueOnlyRemoves(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.WaitForCancel)
	a := h.createBot("Ada", nil)
	b := h.createBot("Bob", nil)
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"memberIds": []string{a.ID, b.ID}}, 201, &g)
	base := "/api/threads/" + g.ThreadID
	h.do("POST", base+"/messages", map[string]any{"text": "first"}, 201, nil)
	var it domain.Item
	// deliver is accepted and ignored: the message waits its turn.
	h.do("POST", base+"/messages", map[string]any{"text": "second", "deliver": "now"}, 201, &it)
	var e apiErr
	h.do("PATCH", base+"/queue/"+it.ID, map[string]any{"text": "changed"}, 409, &e)
	if e.Error.Code != "group_queue" {
		t.Fatalf("%+v", e)
	}
	h.do("POST", base+"/queue/"+it.ID+"/steer", nil, 409, nil)
	h.do("POST", base+"/queue/"+it.ID+"/send-now", nil, 409, nil)
	h.do("PUT", base+"/queue", map[string]any{"itemIds": []string{it.ID}}, 409, nil)
	h.do("DELETE", base+"/queue/"+it.ID, nil, 204, nil)
	h.do("POST", base+"/cancel", nil, 200, nil)
}
