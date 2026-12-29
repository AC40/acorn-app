package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/pages"
)

func TestAButtonOfAPageOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Tracker", nil)
	ctx := context.Background()
	p, _, err := h.app.Pages.Write(ctx, pages.WriteInput{BotID: b.ID, Name: "one", Title: "One", Content: "```acorn\nbutton: Ask\nmessage: Hello there\n```"})
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/pages/" + p.ID + "/data"

	var all struct{ Actions []domain.PageAction }
	h.do("GET", base, nil, 200, &all)
	if len(all.Actions) != 1 || all.Actions[0].Confirmed {
		t.Fatalf("buttons %+v", all)
	}

	key := all.Actions[0].Key
	if b := string(h.do("POST", "/api/pages/"+p.ID+"/actions/"+key+"/run", map[string]any{}, 409, nil)); !strings.Contains(b, "confirm_required") {
		t.Fatal(b)
	}
	var run domain.PageActionRun
	h.do("POST", "/api/pages/"+p.ID+"/actions/"+key+"/run", map[string]any{"confirm": true}, 200, &run)
	h.waitItems(b.ThreadID, func(items []domain.Item) bool {
		for _, it := range items {
			if it.Kind == domain.KindUserMessage && domain.Deref(it.Text) == "Hello there" && it.Status == domain.ItemDone {
				return true
			}
		}
		return false
	})
	h.until("the run of the button", func() bool {
		h.do("GET", base, nil, 200, &all)
		r := all.Actions[0].Run
		return r != nil && r.State == "done"
	})

	var pg map[string]json.RawMessage
	h.do("GET", "/api/pages/"+p.ID, nil, 200, &pg)
	if string(pg["version"]) != "1" {
		t.Fatalf("page %v", pg)
	}
}
