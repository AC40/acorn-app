package acorntools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/tools"
)

func TestGroupTools(t *testing.T) {
	a, ctx := setup(t)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	bob := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	boss := mkBot(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true})

	// Only a bot that may manage bots can make groups.
	ts, _ := a.Tools.ToolsFor(ctx, ada.ID)
	if find(ts, "groups_list") == nil || find(ts, "group_create") != nil || find(ts, "group_update") != nil {
		t.Fatal("ada's group tools are wrong")
	}
	if out := text(call(t, ctx, find(ts, "groups_list"), ada.ID, map[string]any{})); !strings.Contains(out, "no group") {
		t.Fatalf("empty list: %s", out)
	}
	bts, _ := a.Tools.ToolsFor(ctx, boss.ID)
	if find(bts, "group_create") == nil || find(bts, "group_update") == nil {
		t.Fatal("boss cannot make groups")
	}

	g, err := a.Engine.CreateGroup(ctx, domain.GroupInput{Name: domain.Ptr("Pair"), MemberIDs: []string{ada.ID, bob.ID}})
	if err != nil {
		t.Fatal(err)
	}
	out := text(call(t, ctx, find(ts, "groups_list"), ada.ID, map[string]any{}))
	if !strings.Contains(out, `"name": "Pair"`) || !strings.Contains(out, `"handle": "@ada"`) || !strings.Contains(out, `"lead": true`) ||
		!strings.Contains(out, `"you": true`) || !strings.Contains(out, `"handle": "@bob"`) {
		t.Fatalf("list: %s", out)
	}

	// A message in the group; then react from ada's group session goes on
	// the group's message, and search_history looks in the group.
	it, err := a.Engine.SendGroupMessage(ctx, g.ID, engine.MessageInput{Text: "@ada the zebra plan"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		items, _, _ := a.Store.ListItems(ctx, g.ThreadID, 0, 0, 100)
		if n := len(items); n > 0 && items[n-1].Kind == domain.KindTurnSummary {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no answer")
		}
		time.Sleep(10 * time.Millisecond)
	}
	inGroup := func(name string, args any) tools.Result {
		raw, _ := json.Marshal(args)
		res, err := find(ts, name).Handler(ctx, tools.Call{BotID: ada.ID, GroupID: g.ID, Args: raw})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := inGroup("react", map[string]any{"emoji": "👍", "itemId": it.ID}); res.IsError {
		t.Fatalf("react: %s", text(res))
	}
	if got, _ := a.Store.Item(ctx, it.ID); len(got.Reactions) != 1 {
		t.Fatalf("reactions %+v", got.Reactions)
	}
	if out := text(inGroup("search_history", map[string]any{"query": "zebra"})); !strings.Contains(out, "user: @ada the [[zebra]] plan") {
		t.Fatalf("group search: %s", out)
	}
	// Without the group, ada's own thread has no zebra, and she cannot react there.
	if out := text(call(t, ctx, find(ts, "search_history"), ada.ID, map[string]any{"query": "zebra"})); !strings.Contains(out, "Nothing") {
		t.Fatalf("own search: %s", out)
	}
	if res := call(t, ctx, find(ts, "react"), ada.ID, map[string]any{"emoji": "👍", "itemId": it.ID}); !res.IsError {
		t.Fatal("reacted into the group from her own session")
	}
	// Files and page cards from ada's group session go to the group's thread.
	os.WriteFile(filepath.Join(a.Files.HomeDir(ada.Handle), "plan.txt"), []byte("zebra plan"), 0o644)
	if res := inGroup("attach_file", map[string]any{"path": "plan.txt"}); res.IsError {
		t.Fatalf("attach: %s", text(res))
	}
	raw, _ := json.Marshal(map[string]any{"name": "zebra", "title": "Zebra plan", "content": "# Plan"})
	if res, err := find(ts, "page_write").Handler(ctx, tools.Call{BotID: ada.ID, GroupID: g.ID, TurnID: "turn-1", Args: raw}); err != nil || res.IsError {
		t.Fatalf("page_write: %v %s", err, text(res))
	}
	for _, kind := range []string{domain.KindFiles, domain.KindPage} {
		inG, _ := a.Store.ItemsByKind(ctx, g.ThreadID, []string{kind}, 0, 10)
		own, _ := a.Store.ItemsByKind(ctx, ada.ThreadID, []string{kind}, 0, 10)
		if len(inG) != 1 || len(own) != 0 {
			t.Fatalf("%s: %d in the group, %d in ada's thread", kind, len(inG), len(own))
		}
	}
	// A bot that is not a member gets no access through the header.
	raw, _ = json.Marshal(map[string]any{"query": "zebra"})
	res, _ := find(bts, "search_history").Handler(ctx, tools.Call{BotID: boss.ID, GroupID: g.ID, Args: raw})
	if !strings.Contains(text(res), "Nothing") {
		t.Fatalf("outsider searched the group: %s", text(res))
	}
}
