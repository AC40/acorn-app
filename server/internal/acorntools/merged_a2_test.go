package acorntools_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestOneToolListsRoutinesAndEventSources(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBotWith(t, a, ctx, "Ada", domain.BotPermissions{}, domain.PresetAutonomous)
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "routine_create"), b.ID, args{"name": "Water", "prompt": "Say it.", "schedule": args{"type": "interval", "everySeconds": 3600}})
	for _, x := range []args{{"sources": true}, {"sources": "true", "bot": "@ada"}} {
		if out := sameAnswer(t, ctx, ts, b.ID, "routine_list", x, "event_sources", args{}); !strings.Contains(out, "message.received") || strings.Contains(out, "Water") {
			t.Errorf("the sources: %s", out)
		}
	}
	for _, x := range []args{{}, {"sources": false}, {"bot": "@ada"}} {
		if out := text(call(t, ctx, find(ts, "routine_list"), b.ID, x)); !strings.Contains(out, "Water") {
			t.Errorf("%v: %s", x, out)
		}
	}
}

func TestOneToolListsAndReadsPages(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	same := func(x args) string { return sameAnswer(t, ctx, ts, b.ID, "page_read", x, "page_list", args{}) }
	same(args{})
	call(t, ctx, find(ts, "page_write"), b.ID, args{"name": "deals", "title": "Deals", "content": "one body"})
	call(t, ctx, find(ts, "page_write"), b.ID, args{"name": "deals", "title": "Deals", "content": "two body"})
	if out := same(args{"name": ""}); !strings.Contains(out, "deals") || strings.Contains(out, "body") {
		t.Errorf("the list: %s", out)
	}
	for v, want := range map[int]string{0: "two body", 1: "one body"} {
		if out := text(call(t, ctx, find(ts, "page_read"), b.ID, args{"name": "deals", "version": v})); !strings.Contains(out, want) {
			t.Errorf("version %d: %s", v, out)
		}
	}
	if r := call(t, ctx, find(ts, "page_read"), b.ID, args{"version": 1}); !r.IsError || !strings.Contains(text(r), "version does not go with") {
		t.Errorf("a version of no page: %s", text(r))
	}
}
