package api_test

import (
	"encoding/json"
	"sync"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
)

// A message sent twice with one clientId (the app never got the first
// answer) is one message and one turn.
func TestRepeatedSendAddsNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.Echo)
	b := h.createBot("Once", nil)
	url := "/api/threads/" + b.ThreadID + "/messages"
	body := map[string]any{"text": "only once", "clientId": "c-1"}
	var first, again domain.Item
	h.do("POST", url, body, 201, &first)
	h.do("POST", url, body, 201, &again)
	if first.ID == "" || again.ID != first.ID {
		t.Fatalf("%q then %q", first.ID, again.ID)
	}
	// All at once.
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Go(func() {
			var it domain.Item
			h.do("POST", url, map[string]any{"text": "race", "clientId": "c-2"}, 201, &it)
			ids[i] = it.ID
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("ids %v", ids)
		}
	}
	h.do("POST", url, map[string]any{"text": "last"}, 201, nil)
	h.waitPrompts(3)
	h.waitStatus(b.ID, func(st domain.BotStatus) bool { return st.State == domain.StateIdle && st.QueueLength == 0 })
	n := 0
	for _, r := range h.fake.Runtimes() {
		n += len(r.Prompts())
	}
	if n != 3 {
		t.Fatalf("%d turns, want 3", n)
	}
	// The same id in another thread is another message.
	c := h.createBot("Other", nil)
	var other domain.Item
	h.do("POST", "/api/threads/"+c.ThreadID+"/messages", body, 201, &other)
	if other.ID == first.ID {
		t.Fatal("found a message of another thread")
	}
	// Groups too.
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"memberIds": []string{b.ID, c.ID}}, 201, &g)
	var g1, g2 domain.Item
	h.do("POST", "/api/threads/"+g.ThreadID+"/messages", body, 201, &g1)
	h.do("POST", "/api/threads/"+g.ThreadID+"/messages", body, 201, &g2)
	if g1.ID != g2.ID || g1.ID == first.ID {
		t.Fatalf("group %q %q", g1.ID, g2.ID)
	}
}

func TestQuotesAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.Echo)
	b := h.createBot("Quo", nil)
	url := "/api/threads/" + b.ThreadID + "/messages"
	var a domain.Item
	h.do("POST", url, map[string]any{"text": "alpha\nbeta"}, 201, &a)
	msg := map[string]any{"itemId": a.ID, "quote": "beta", "comment": " is this right? "}
	file := map[string]any{"file": map[string]any{"root": "shared", "path": "/notes.md", "fromLine": 3, "toLine": 4}, "quote": "  one\n  two"}

	var it domain.Item
	h.do("POST", url, map[string]any{"text": "", "quotes": []any{msg, file}}, 201, &it)
	var d domain.UserMessageData
	if err := json.Unmarshal(it.Data, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Quotes) != 2 || d.Quotes[0].Seq != a.Seq || d.Quotes[0].Comment != "is this right?" || d.Quotes[0].Quote != "beta" {
		t.Fatalf("data %s", it.Data)
	}
	if f := d.Quotes[1].File; f == nil || f.Name != "notes.md" || f.Lines() != "lines 3-4" || d.Quotes[1].Quote != "  one\n  two" {
		t.Fatalf("file quote %s", it.Data)
	}
	// A quote alone says nothing; it needs a comment or a text.
	h.do("POST", url, map[string]any{"text": " ", "quotes": []any{file}}, 400, nil)
	for _, bad := range []map[string]any{
		{"quote": "x"},
		{"itemId": a.ID, "quote": " "},
		{"itemId": "nope", "quote": "x"},
		{"file": map[string]any{"root": "etc", "path": "/passwd", "fromLine": 1}, "quote": "x"},
		{"file": map[string]any{"root": "shared", "path": "/a"}, "quote": "x"},
	} {
		h.do("POST", url, map[string]any{"text": "x", "quotes": []any{bad}}, 400, nil)
	}
}
