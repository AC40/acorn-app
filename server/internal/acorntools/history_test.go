package acorntools_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/memory"
)

func TestHistoryTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	o := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	first := say(t, a, ctx, b, "The wifi password hint is the cat's name")
	for i := range 6 {
		say(t, a, ctx, b, "filler message "+string(rune('a'+i)))
	}
	say(t, a, ctx, o, "wifi of another bot")

	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	for _, n := range []string{"search_history", "read_history", "react"} {
		if find(ts, n) == nil {
			t.Fatalf("tool %s missing", n)
		}
	}
	out := text(call(t, ctx, find(ts, "search_history"), b.ID, map[string]any{"query": "wifi"}))
	if !strings.Contains(out, "#1 · ") || !strings.Contains(out, "user: The [[wifi]] password") || strings.Contains(out, "another bot") {
		t.Fatalf("search:\n%s", out)
	}
	if out := text(call(t, ctx, find(ts, "search_history"), b.ID, map[string]any{"query": "zebra"})); !strings.Contains(out, "Nothing") {
		t.Fatalf("no hits: %s", out)
	}
	if res := call(t, ctx, find(ts, "search_history"), b.ID, map[string]any{"query": " "}); !res.IsError {
		t.Fatal("empty query accepted")
	}

	out = text(call(t, ctx, find(ts, "read_history"), b.ID, map[string]any{"seq": 1, "after": 2}))
	if !strings.HasPrefix(out, "#1 · ") || !strings.Contains(out, "user: The wifi password") ||
		!strings.Contains(out, "#2 · ") || !strings.Contains(out, "you: echo:") || strings.Contains(out, "#4 ·") {
		t.Fatalf("read:\n%s", out)
	}
	if res := call(t, ctx, find(ts, "read_history"), b.ID, map[string]any{"seq": 0}); !res.IsError {
		t.Fatal("seq 0 accepted")
	}

	if out := text(call(t, ctx, find(ts, "react"), b.ID, map[string]any{"emoji": "👀", "seq": 1})); !strings.Contains(out, "Reacted") {
		t.Fatal(out)
	}
	call(t, ctx, find(ts, "react"), b.ID, map[string]any{"emoji": "✅", "itemId": first.ID})
	it, _ := a.Store.Item(ctx, first.ID)
	if len(it.Reactions) != 1 || it.Reactions[0].Emoji != "✅" || it.Reactions[0].Author.Type != domain.AuthorBot || domain.Deref(it.Reactions[0].Author.ID) != b.ID {
		t.Fatalf("reactions %+v", it.Reactions)
	}
	out = text(call(t, ctx, find(ts, "read_history"), b.ID, map[string]any{"seq": 1, "after": 0}))
	if !strings.Contains(out, "[you reacted ✅]") {
		t.Fatalf("reaction not shown: %s", out)
	}
	call(t, ctx, find(ts, "react"), b.ID, map[string]any{"emoji": "✅", "itemId": first.ID, "remove": true})
	if it, _ := a.Store.Item(ctx, first.ID); len(it.Reactions) != 0 {
		t.Fatalf("not removed %+v", it.Reactions)
	}
	if res := call(t, ctx, find(ts, "react"), b.ID, map[string]any{"emoji": "👍", "seq": 2}); !res.IsError {
		t.Fatal("reacted to its own answer")
	}
	if res := call(t, ctx, find(ts, "react"), b.ID, map[string]any{"emoji": "👍"}); !res.IsError {
		t.Fatal("reacted without a target while idle")
	}
	otherMsg, _ := a.Store.ItemBySeq(ctx, o.ThreadID, 1)
	if res := call(t, ctx, find(ts, "react"), b.ID, map[string]any{"emoji": "👍", "itemId": otherMsg.ID}); !res.IsError {
		t.Fatal("reacted in another thread")
	}
	if res := call(t, ctx, find(ts, "react"), b.ID, map[string]any{"emoji": "ok", "seq": 1}); !res.IsError {
		t.Fatal("text accepted as emoji")
	}
}

func TestSearchHidesAForgottenNameThatTheSnippetCutsInTwo(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	say(t, a, ctx, b, "Wifi "+strings.Repeat("soup ", 22)+"Rosalind Okafor "+strings.Repeat("bread ", 40))
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	search := func() string {
		return text(call(t, ctx, find(ts, "search_history"), b.ID, map[string]any{"query": "wifi"}))
	}
	if out := search(); !strings.Contains(out, "Rosalind") || strings.Contains(out, "Okafor") {
		t.Fatalf("the snippet does not cut the name: %s", out)
	}
	if _, err := a.Memory.ForgetEverywhere(ctx, memory.Forget{BotID: b.ID, Words: []string{"Rosalind Okafor"}}); err != nil {
		t.Fatal(err)
	}
	if out := search(); strings.Contains(out, "Rosalind") || !strings.Contains(out, "soup") {
		t.Errorf("after forgetting: %s", out)
	}
}
