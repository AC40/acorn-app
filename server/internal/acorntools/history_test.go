package acorntools_test

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
)

func TestHistoryTools(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	o := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	send := func(bot domain.Bot, text string) domain.Item {
		t.Helper()
		it, err := a.Engine.SendUserMessage(ctx, bot.ID, engine.MessageInput{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			items, _, _ := a.Store.ListItems(ctx, bot.ThreadID, 0, 0, 200)
			if n := len(items); n > 0 && items[n-1].Kind == domain.KindTurnSummary && items[n-1].Seq > it.Seq {
				return it
			}
			if time.Now().After(deadline) {
				t.Fatal("turn did not end")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	first := send(b, "The wifi password hint is the cat's name")
	for i := range 6 {
		send(b, "filler message "+string(rune('a'+i)))
	}
	send(o, "wifi of another bot")

	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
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

	// react: by seq, replace, remove; only user and bot messages of the own thread.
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
