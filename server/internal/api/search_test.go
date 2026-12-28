package api_test

import (
	"encoding/json"
	"net/url"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
)

type searchRes struct {
	Hits    []domain.SearchHit `json:"hits"`
	HasMore bool               `json:"hasMore"`
}

func TestSearchAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	a := h.createBot("Ada", nil)
	b := h.createBot("Bob", nil)
	h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "Remember the quarterly budget review"}, 201, nil)
	h.waitItems(a.ThreadID, hasKind(domain.KindTurnSummary, 1))
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "budget for the garden"}, 201, nil)
	h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))

	get := func(q string) searchRes {
		var r searchRes
		h.do("GET", "/api/search?"+q, nil, 200, &r)
		return r
	}
	if r := get("q=budget"); len(r.Hits) != 4 || r.HasMore {
		t.Fatalf("all: %+v", r)
	}
	r := get("q=budg&botId=" + a.ID + "&kind=user_message")
	if len(r.Hits) != 1 || r.Hits[0].BotID != a.ID || r.Hits[0].Kind != domain.KindUserMessage ||
		r.Hits[0].Snippet != "Remember the quarterly budget review" || len(r.Hits[0].Ranges) != 1 ||
		r.Hits[0].Ranges[0] != (domain.TextRange{Start: 23, Length: 6}) || r.Hits[0].Seq != 1 {
		t.Fatalf("filtered: %+v", r)
	}
	if r := get("q=budget&botId=" + b.Handle + "&kind=assistant_message,user_message&limit=1"); len(r.Hits) != 1 || !r.HasMore || r.Hits[0].BotID != b.ID {
		t.Fatalf("handle + limit: %+v", r)
	}
	if r := get("q=budget&botId=" + a.ID + "&before=2"); len(r.Hits) != 1 || r.Hits[0].Seq != 1 {
		t.Fatalf("before: %+v", r)
	}
	if r := get("q=" + url.QueryEscape(`"garden budget"`)); len(r.Hits) != 0 {
		t.Fatalf("phrase in wrong order: %+v", r)
	}
	if r := get("q=" + url.QueryEscape(`"for the garden"`) + "&order=newest"); len(r.Hits) != 2 {
		t.Fatalf("phrase: %+v", r)
	}
	if r := get("q="); r.Hits == nil || len(r.Hits) != 0 {
		t.Fatalf("empty query: %+v", r)
	}
	h.do("GET", "/api/search?q=x&kind=thinking", nil, 400, nil)
	h.do("GET", "/api/search?q=x&botId=nobody", nil, 404, nil)
	h.do("GET", "/api/search?q=x&before=abc", nil, 400, nil)
}

func TestReplyAndReactionsAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	a := h.createBot("Ada", nil)
	var first domain.Item
	h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "Hello there"}, 201, &first)
	items := h.waitItems(a.ThreadID, hasKind(domain.KindTurnSummary, 1))
	var answer domain.Item
	for _, it := range items {
		if it.Kind == domain.KindAssistantMessage {
			answer = it
		}
	}

	var reply domain.Item
	h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "Why?", "replyTo": map[string]any{"itemId": answer.ID}}, 201, &reply)
	var d domain.UserMessageData
	_ = json.Unmarshal(reply.Data, &d)
	if d.ReplyTo == nil || d.ReplyTo.ItemID != answer.ID || d.ReplyTo.Seq != answer.Seq || d.ReplyTo.Excerpt == "" {
		t.Fatalf("reply data %s", reply.Data)
	}
	h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "And this?", "replyTo": map[string]any{"itemId": answer.ID, "quote": "one\ntwo"}}, 201, &reply)
	d = domain.UserMessageData{}
	_ = json.Unmarshal(reply.Data, &d)
	if d.ReplyTo == nil || d.ReplyTo.Quote != "one\ntwo" || d.ReplyTo.Excerpt != "one two" {
		t.Fatalf("part data %s", reply.Data)
	}
	h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "x", "replyTo": map[string]any{"itemId": "nope"}}, 400, nil)
	h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "x", "replyTo": map[string]any{}}, 400, nil)

	sub, _, _, _ := h.app.Bus.Subscribe(0, 64)
	defer sub.Close()
	var it domain.Item
	h.do("POST", "/api/items/"+answer.ID+"/reactions", map[string]any{"emoji": "👍"}, 200, &it)
	if len(it.Reactions) != 1 || it.Reactions[0].Emoji != "👍" || it.Reactions[0].Author.Type != domain.AuthorUser {
		t.Fatalf("add %+v", it.Reactions)
	}
	waitUpdate := func(n int) domain.Item {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-sub.C:
				if ev.Type != events.TypeItemUpdated {
					continue
				}
				var got domain.Item
				_ = json.Unmarshal(ev.Data, &got)
				if got.ID == answer.ID && len(got.Reactions) == n {
					return got
				}
			case <-deadline:
				t.Fatalf("no item.updated with %d reactions", n)
			}
		}
	}
	waitUpdate(1)
	h.do("POST", "/api/items/"+answer.ID+"/reactions", map[string]any{"emoji": "👍"}, 200, &it)
	h.do("POST", "/api/items/"+answer.ID+"/reactions", map[string]any{"emoji": "❤️"}, 200, &it)
	if len(it.Reactions) != 2 {
		t.Fatalf("second %+v", it.Reactions)
	}
	waitUpdate(2)
	h.do("DELETE", "/api/items/"+answer.ID+"/reactions?emoji="+url.QueryEscape("👍"), nil, 200, &it)
	if len(it.Reactions) != 1 || it.Reactions[0].Emoji != "❤️" {
		t.Fatalf("remove %+v", it.Reactions)
	}
	waitUpdate(1)
	for _, li := range h.waitItems(a.ThreadID, hasKind(domain.KindTurnSummary, 2)) {
		if li.ID == answer.ID && len(li.Reactions) != 1 {
			t.Fatalf("listed %+v", li.Reactions)
		}
	}
	h.do("POST", "/api/items/"+answer.ID+"/reactions", map[string]any{"emoji": "hello"}, 400, nil)
	h.do("POST", "/api/items/"+answer.ID+"/reactions", map[string]any{"emoji": ""}, 400, nil)
	h.do("POST", "/api/items/nope/reactions", map[string]any{"emoji": "👍"}, 404, nil)
	for _, li := range items {
		if li.Kind == domain.KindTurnSummary {
			h.do("POST", "/api/items/"+li.ID+"/reactions", map[string]any{"emoji": "👍"}, 400, nil)
		}
	}
}

func TestTheTextOfAPageButtonIsMarkedAsSuch(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	a := h.createBot("Ada", nil)
	page := domain.Page{ID: "p1", BotID: a.ID, Name: "prices", Title: "Prices", Format: "markdown", Content: domain.Ptr("x"), Version: 1, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
	if err := h.app.Store.SavePage(t.Context(), page, "bot", nil); err != nil {
		t.Fatal(err)
	}
	for pageID, prepared := range map[string]bool{"": false, "p1": true} {
		var it domain.Item
		h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "Send it", "pageId": pageID}, 201, &it)
		var d domain.UserMessageData
		if err := json.Unmarshal(it.Data, &d); err != nil || d.Prepared != prepared {
			t.Errorf("page %q: %v %s", pageID, err, it.Data)
		}
	}
	h.do("POST", "/api/threads/"+a.ThreadID+"/messages", map[string]any{"text": "Send it", "pageId": "gone"}, 404, nil)
}
