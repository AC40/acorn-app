package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/pages"
	"acorn/internal/store"
	"acorn/internal/trash"
)

func (h *harness) bots() map[string]domain.Bot {
	var bs []domain.Bot
	h.do("GET", "/api/bots", nil, 200, &bs)
	out := map[string]domain.Bot{}
	for _, b := range bs {
		out[b.ID] = b
	}
	return out
}

func (h *harness) deleted() []domain.DeletedThing {
	var ds []domain.DeletedThing
	h.do("GET", "/api/deleted", nil, 200, &ds)
	return ds
}

// say sends a message and waits for the echo.
func (h *harness) say(b domain.Bot, text string) []domain.Item {
	h.t.Helper()
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": text}, 201, nil)
	return h.waitItems(b.ThreadID, func(items []domain.Item) bool {
		asked := false
		for _, it := range items {
			if it.Kind == domain.KindUserMessage && domain.Deref(it.Text) == text {
				asked = true
			} else if asked && it.Kind == "turn_summary" {
				return true
			}
		}
		return false
	})
}

func TestChatListPinsSectionsHiddenMuted(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	a, b, c := h.createBot("Ada", nil), h.createBot("Bob", nil), h.createBot("Cy", nil)
	var l domain.ChatList
	h.do("GET", "/api/chat-list", nil, 200, &l)
	if len(l.Pins)+len(l.Sections)+len(l.Chats) != 0 {
		t.Fatalf("a new list is empty: %+v", l)
	}
	h.do("PATCH", "/api/chat-list/chats/"+a.ID, map[string]any{"pinned": true}, 200, &l)
	h.do("PATCH", "/api/chat-list/chats/"+b.ID, map[string]any{"pinned": true}, 200, &l)
	h.do("PUT", "/api/chat-list/pins", map[string]any{"ids": []string{b.ID, a.ID, "nobody", b.ID}}, 200, &l)
	if strings.Join(l.Pins, ",") != b.ID+","+a.ID {
		t.Fatalf("pins %v", l.Pins)
	}
	h.do("PATCH", "/api/chat-list/chats/nobody", map[string]any{"pinned": true}, 404, nil)

	h.do("POST", "/api/chat-list/sections", map[string]any{"name": " "}, 400, nil)
	h.do("POST", "/api/chat-list/sections", map[string]any{"name": "Work", "chatIds": []string{a.ID}}, 200, &l)
	work := l.Sections[0]
	if work.Name != "Work" || l.Chats[a.ID].SectionID != work.ID || len(l.Pins) != 1 {
		t.Fatalf("section %+v", l)
	}
	h.do("POST", "/api/chat-list/sections", map[string]any{"name": "Home"}, 200, &l)
	h.do("PATCH", "/api/chat-list/sections/"+l.Sections[1].ID, map[string]any{"index": 0, "folded": true}, 200, &l)
	if l.Sections[0].Name != "Home" || !l.Sections[0].Folded || l.Sections[1].ID != work.ID {
		t.Fatalf("moved %+v", l.Sections)
	}
	h.do("PATCH", "/api/chat-list/chats/"+c.ID, map[string]any{"sectionId": "gone"}, 400, nil)
	h.do("PATCH", "/api/chat-list/chats/"+c.ID, map[string]any{"hidden": true, "muted": true}, 200, &l)
	if p := l.Chats[c.ID]; !p.Hidden || !p.Muted {
		t.Fatalf("place %+v", p)
	}
	// Pinning a hidden chat shows it; deleting a section frees its chats.
	l = domain.ChatList{} // Unmarshal would keep old map entries
	h.do("PATCH", "/api/chat-list/chats/"+c.ID, map[string]any{"pinned": true, "muted": false}, 200, &l)
	if _, ok := l.Chats[c.ID]; ok {
		t.Fatalf("a chat with nothing set stays out of the answer: %+v", l.Chats)
	}
	l = domain.ChatList{}
	h.do("DELETE", "/api/chat-list/sections/"+work.ID, nil, 200, &l)
	if len(l.Sections) != 1 || l.Chats[a.ID].SectionID != "" {
		t.Fatalf("after delete %+v", l)
	}
	// A deleted bot leaves the list and comes back to its pin.
	h.do("DELETE", "/api/bots/"+b.ID, nil, 204, nil)
	h.do("GET", "/api/chat-list", nil, 200, &l)
	if strings.Join(l.Pins, ",") != c.ID {
		t.Fatalf("pins with a deleted bot %v", l.Pins)
	}
	h.do("PUT", "/api/chat-list/pins", map[string]any{"ids": []string{c.ID, a.ID}}, 200, &l)
	h.do("POST", "/api/deleted/bot/"+b.ID+"/restore", nil, 200, nil)
	h.do("GET", "/api/chat-list", nil, 200, &l)
	if strings.Join(l.Pins, ",") != c.ID+","+a.ID+","+b.ID {
		t.Fatalf("pins after restore %v", l.Pins)
	}
}

func TestSnoozeNote(t *testing.T) { // not parallel: it counts milliseconds
	h := newHarness(t, nil)
	ctx := context.Background()
	b := h.createBot("Ada", nil)
	n, err := h.app.Notify.Notify(ctx, b.ID, "Look", "At this", nil)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	h.do("POST", "/api/notifications/"+n.ID+"/snooze", map[string]any{"until": past}, 400, nil)
	soon := time.Now().Add(300 * time.Millisecond)
	var got domain.Notification
	h.do("POST", "/api/notifications/"+n.ID+"/snooze", map[string]any{"until": soon}, 200, &got)
	if got.SnoozedUntil == nil {
		t.Fatal("note not snoozed")
	}
	// "Mark all read" leaves a snoozed note alone.
	h.do("POST", "/api/notifications/read", map[string]any{"all": true}, 204, nil)
	var ns []domain.Notification
	h.until("the note to come back", func() bool {
		ns = nil
		h.do("GET", "/api/notifications", nil, 200, &ns)
		return ns[0].SnoozedUntil == nil
	})
	if ns[0].Read || ns[0].ReturnedAt == nil {
		t.Fatalf("a note comes back unread: %+v", ns[0])
	}
}

func TestReadNotesReachTheOtherDevices(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	var ids []string
	for _, title := range []string{"One", "Two", "Three"} {
		n, err := h.app.Notify.Notify(context.Background(), b.ID, title, "text", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n.ID)
	}
	sub, _, _, _ := h.app.Bus.Subscribe(0, 100)
	defer sub.Close()
	read := func(body map[string]any) []string {
		h.do("POST", "/api/notifications/read", body, 204, nil)
		h.app.Bus.Publish("test.end", nil)
		var got []string
		for {
			ev := <-sub.C
			if ev.Type == "test.end" {
				return got
			}
			var n domain.Notification
			if ev.Type == events.TypeNotificationUpdated && json.Unmarshal(ev.Data, &n) == nil && n.Read {
				got = append(got, n.ID)
			}
		}
	}
	if got := read(map[string]any{"ids": ids[:1]}); !slices.Equal(got, ids[:1]) {
		t.Fatalf("one read: %v", got)
	}
	// The one that is read already changes nothing.
	if got := read(map[string]any{"all": true}); len(got) != 2 || slices.Contains(got, ids[0]) {
		t.Fatalf("all read: %v", got)
	}
}

func TestMarkUnread(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	h.do("POST", "/api/threads/"+b.ThreadID+"/unread", nil, 409, nil)
	items := h.say(b, "hello")
	last := items[len(items)-1].Seq
	h.do("POST", "/api/threads/"+b.ThreadID+"/read", map[string]any{"seq": last}, 204, nil)
	if n := h.bots()[b.ID].UnreadCount; n != 0 {
		t.Fatalf("unread %d", n)
	}
	h.do("POST", "/api/threads/"+b.ThreadID+"/unread", nil, 204, nil)
	h.do("POST", "/api/threads/"+b.ThreadID+"/unread", nil, 204, nil) // twice is the same
	if n := h.bots()[b.ID].UnreadCount; n != 1 {
		t.Fatalf("unread %d, want 1", n)
	}
	h.do("POST", "/api/threads/"+b.ThreadID+"/read", map[string]any{"seq": last}, 204, nil)
	if got := h.bots()[b.ID]; got.LastReadSeq == 0 {
		t.Fatal("the read position is not in the bot")
	}
	if n := h.bots()[b.ID].UnreadCount; n != 0 {
		t.Fatalf("unread %d after reading", n)
	}
}

func TestDeletedBotComesBackWhole(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	a, b := h.createBot("Ada", nil), h.createBot("Bob", nil)
	h.say(a, "remember the blue door")
	home := h.app.Files.HomeDir(a.Handle)
	if err := os.WriteFile(filepath.Join(home, "notes.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	var m domain.Memory
	h.do("POST", "/api/bots/"+a.ID+"/memories", map[string]any{"content": "likes blue"}, 201, &m)
	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": a.ID, "name": "Hourly", "prompt": "Look.", "enabled": true,
		"triggers": []map[string]any{{"type": "schedule", "schedule": map[string]any{"type": "interval", "everySeconds": 3600}}}}, 201, &r)
	var rule domain.ApprovalRule
	h.do("POST", "/api/approval-rules", map[string]any{"botId": a.ID, "action": "allow", "match": map[string]any{"kind": "execute"}}, 201, &rule)
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"name": "Two", "memberIds": []string{a.ID, b.ID}}, 201, &g)

	h.do("DELETE", "/api/bots/"+a.ID, nil, 204, nil)
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("home still there")
	}
	var rs []domain.Routine
	h.do("GET", "/api/routines", nil, 200, &rs)
	var rules []domain.ApprovalRule
	h.do("GET", "/api/approval-rules", nil, 200, &rules)
	if len(rs)+len(rules) != 0 {
		t.Fatalf("a deleted bot still has %d routines and %d rules", len(rs), len(rules))
	}
	h.do("POST", "/api/routines/"+r.ID+"/run", nil, 404, nil)
	ds := h.deleted()
	if len(ds) != 1 || ds[0].Kind != "bot" || ds[0].PurgeAt == nil || ds[0].Avatar == nil {
		t.Fatalf("deleted list %+v", ds)
	}
	// Its schedule came due many times while it was away.
	trig := r.Triggers[0]
	missed := time.Now().Add(-72 * time.Hour)
	trig.State.NextRunAt = &missed
	if err := h.app.Store.UpdateTriggerState(ctx, trig.ID, false, trig.State, time.Now()); err != nil {
		t.Fatal(err)
	}

	other := h.createBot("Ada", nil) // takes the handle
	if other.Handle != a.Handle {
		t.Fatalf("handle %q", other.Handle)
	}
	var res domain.RestoreResult
	h.do("POST", "/api/deleted/bot/"+a.ID+"/restore", nil, 200, &res)
	if !strings.Contains(res.Note, "@ada-2") {
		t.Fatalf("note %q", res.Note)
	}
	h.do("POST", "/api/deleted/bot/"+a.ID+"/restore", nil, 404, nil)
	back := h.bots()[a.ID]
	if back.Handle != "ada-2" || back.ThreadID != a.ThreadID {
		t.Fatalf("back %+v", back)
	}
	if txt, _ := os.ReadFile(filepath.Join(h.app.Files.HomeDir("ada-2"), "notes.txt")); string(txt) != "mine" {
		t.Fatal("files are not back")
	}
	if _, err := os.Stat(filepath.Join(h.app.Files.HomeDir(other.Handle), "notes.txt")); err == nil {
		t.Fatal("the other bot got the files")
	}
	h.do("GET", "/api/routines", nil, 200, &rs)
	if len(rs) != 1 || rs[0].NextRunAt == nil || !rs[0].NextRunAt.After(time.Now()) {
		t.Fatalf("routines %+v", rs)
	}
	time.Sleep(100 * time.Millisecond)
	var runs []domain.RoutineRun
	h.do("GET", "/api/routines/"+r.ID+"/runs", nil, 200, &runs)
	if len(runs) != 0 {
		t.Fatalf("missed runs ran after the restore: %+v", runs)
	}
	h.do("GET", "/api/approval-rules", nil, 200, &rules)
	var ms []domain.Memory
	h.do("GET", "/api/bots/"+a.ID+"/memories", nil, 200, &ms)
	h.do("GET", "/api/groups/"+g.ID, nil, 200, &g)
	if len(rules) != 1 || len(ms) != 1 || strings.Join(g.MemberIDs, ",") != a.ID+","+b.ID {
		t.Fatalf("rules %d memories %d members %v", len(rules), len(ms), g.MemberIDs)
	}
	h.say(back, "still there?") // it works again
}

func TestPurge(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	a, b := h.createBot("Ada", nil), h.createBot("Bob", nil)
	for _, x := range []domain.Bot{a, b} {
		h.say(x, "the purple elephant")
		h.do("POST", "/api/bots/"+x.ID+"/memories", map[string]any{"content": "elephant"}, 201, nil)
	}
	var r domain.Routine
	h.do("POST", "/api/routines", map[string]any{"botId": a.ID, "name": "Bills", "prompt": "Look.", "notify": "always", "enabled": true,
		"triggers": []map[string]any{{"type": "webhook"}}}, 201, &r)
	h.do("POST", "/api/routines/"+r.ID+"/run", nil, 202, nil)
	h.until("the report", func() bool {
		var reps []domain.RoutineReport
		h.do("GET", "/api/routines/"+r.ID+"/reports", nil, 200, &reps)
		return len(reps) == 1
	})
	page, _, err := h.app.Pages.Write(ctx, pages.WriteInput{BotID: a.ID, Name: "deals", Title: "Deals", Format: "html", Content: "<p>Deals</p>"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.Pages.CreateCollection(ctx, page, pages.NewCollection{Name: "deals", Columns: []pages.ColumnInput{{Name: "who", Type: "text"}}}, pages.UserActor("")); err != nil {
		t.Fatal(err)
	}
	h.do("DELETE", "/api/deleted/bot/"+a.ID, nil, 404, nil) // live: never
	h.do("DELETE", "/api/bots/"+a.ID, nil, 204, nil)
	if n := h.app.Trash.Sweep(ctx); n != 0 {
		t.Fatalf("swept %d too early", n)
	}
	h.app.Trash.SetClock(func() time.Time { return time.Now().Add(store.KeepDeleted + time.Hour) })
	if n := h.app.Trash.Sweep(ctx); n != 1 {
		t.Fatalf("swept %d, want 1", n)
	}
	for _, q := range []string{`SELECT COUNT(*) FROM bots WHERE id = ?1`, `SELECT COUNT(*) FROM memories WHERE bot_id = ?1`,
		`SELECT COUNT(*) FROM routines WHERE bot_id = ?1`, `SELECT COUNT(*) FROM routine_reports WHERE ?1 != ''`,
		`SELECT COUNT(*) FROM pages WHERE bot_id = ?1`, `SELECT COUNT(*) FROM collections WHERE ?1 != ''`,
		`SELECT COUNT(*) FROM turns WHERE bot_id = ?1`, `SELECT COUNT(*) FROM threads WHERE bot_id = ?1`,
		`SELECT COUNT(*) FROM items WHERE thread_id = '` + a.ThreadID + `' AND ?1 != ''`} {
		var n int
		if err := h.app.Store.DB().QueryRow(q, a.ID).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: %d %v", q, n, err)
		}
	}
	if des, _ := os.ReadDir(filepath.Join(h.app.Opts.DataDir, "archive")); len(des) != 0 {
		t.Fatalf("archive still has %d folders", len(des))
	}
	// Bob is untouched, and search still works.
	h.waitItems(b.ThreadID, hasKind(domain.KindUserMessage, 1))
	var ms []domain.Memory
	h.do("GET", "/api/bots/"+b.ID+"/memories?q=elephant", nil, 200, &ms)
	if len(ms) != 1 {
		t.Fatalf("bob remembers %d things", len(ms))
	}
	if len(h.deleted()) != 0 {
		t.Fatal("still listed")
	}
	// A bot deleted before this version has no end date and stays.
	h.do("DELETE", "/api/bots/"+b.ID, nil, 204, nil)
	if _, err := h.app.Store.DB().Exec(`UPDATE bots SET purge_at = NULL, trash = NULL WHERE id = ?`, b.ID); err != nil {
		t.Fatal(err)
	}
	if n := h.app.Trash.Sweep(ctx); n != 0 || len(h.deleted()) != 1 {
		t.Fatal("an old deleted bot must stay")
	}
	h.do("POST", "/api/deleted/bot/"+b.ID+"/restore", nil, 200, nil)
	if _, err := os.Stat(h.app.Files.HomeDir(b.Handle)); err != nil {
		t.Fatal("the folder of an old deleted bot was not found")
	}
}

// The background tasks of a deleted bot hide with it, come back with it and
// go for good with it. What it did for another bot stays there.
func TestTasksOfDeletedBot(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	a, b := h.createBot("Ada", nil), h.createBot("Bob", nil)
	now := time.Now()
	task := func(id string, owner, worker domain.Bot) domain.Task {
		return domain.Task{ID: id, BatchID: id, OwnerID: owner.ID, WorkerID: worker.ID, ThreadID: "th-" + id, Kind: "agent", Title: id,
			Prompt: "x", StartedBy: "user", Report: "end", State: domain.TaskDone, CreatedAt: now, UpdatedAt: now}
	}
	if err := h.app.Store.CreateTasks(ctx, []domain.Task{task("own", a, a), task("helped", b, a)}); err != nil {
		t.Fatal(err)
	}
	list := func() (ids []string) {
		var ts []domain.Task
		h.do("GET", "/api/tasks", nil, 200, &ts)
		for _, x := range ts {
			ids = append(ids, x.ID)
		}
		slices.Sort(ids)
		return ids
	}
	if got := list(); len(got) != 2 {
		t.Fatalf("tasks: %v", got)
	}
	h.do("DELETE", "/api/bots/"+a.ID, nil, 204, nil)
	if got := list(); len(got) != 1 || got[0] != "helped" {
		t.Fatalf("after delete: %v", got)
	}
	h.do("POST", "/api/deleted/bot/"+a.ID+"/restore", nil, 200, nil)
	if got := list(); len(got) != 2 {
		t.Fatalf("after restore: %v", got)
	}
	if err := h.app.Store.SetAppleGrants(ctx, a.ID, []string{"calendar"}, now); err != nil {
		t.Fatal(err)
	}
	h.do("DELETE", "/api/bots/"+a.ID, nil, 204, nil)
	h.do("DELETE", "/api/deleted/bot/"+a.ID, nil, 204, nil)
	if gs, err := h.app.Store.AppleGrants(ctx); err != nil || len(gs[a.ID]) != 0 {
		t.Fatalf("grants left: %v %v", gs, err)
	}
	if _, err := h.app.Store.Task(ctx, "own"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("own task: %v", err)
	}
	if _, err := h.app.Store.Task(ctx, "helped"); err != nil {
		t.Fatalf("task of another bot: %v", err)
	}
	var n int
	if err := h.app.Store.DB().QueryRow(`SELECT COUNT(*) FROM threads WHERE id = 'th-own'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("thread left: %d %v", n, err)
	}
}

func TestUndoSmallThings(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	b := h.createBot("Ada", nil)
	var m domain.Memory
	h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": "a green fish"}, 201, &m)
	h.do("DELETE", "/api/memories/"+m.ID, nil, 204, nil)
	var ms []domain.Memory
	h.do("GET", "/api/bots/"+b.ID+"/memories?q=fish", nil, 200, &ms)
	if len(ms) != 0 {
		t.Fatal("a deleted memory is found")
	}
	h.do("PATCH", "/api/memories/"+m.ID, map[string]any{"content": "x"}, 404, nil)
	h.do("POST", "/api/deleted/memory/"+m.ID+"/restore", nil, 200, nil)
	h.do("GET", "/api/bots/"+b.ID+"/memories?q=fish", nil, 200, &ms)
	if len(ms) != 1 {
		t.Fatal("the memory did not come back")
	}

	var x domain.Secret
	h.do("POST", "/api/secrets", map[string]any{"name": "TOKEN", "value": "s3cr3t-value"}, 201, &x)
	h.do("DELETE", "/api/secrets/"+x.ID, nil, 204, nil)
	var rows int
	_ = h.app.Store.DB().QueryRow(`SELECT COUNT(*) FROM secrets`).Scan(&rows)
	if rows != 0 || len(h.deleted()) != 0 {
		t.Fatal("a deleted secret must leave the database and is not listed")
	}
	h.do("POST", "/api/deleted/secret/"+x.ID+"/restore", nil, 200, nil)
	if v, err := h.app.Store.SecretValue(ctx, "TOKEN", time.Time{}); err != nil || v != "s3cr3t-value" {
		t.Fatal("the secret did not come back", err)
	}
	h.do("DELETE", "/api/secrets/"+x.ID, nil, 204, nil)
	h.app.Trash.SetClock(func() time.Time { return time.Now().Add(trash.SecretUndo + time.Second) })
	h.do("POST", "/api/deleted/secret/"+x.ID+"/restore", nil, 404, nil)

	n, _ := h.app.Notify.Notify(ctx, b.ID, "Hi", "there", nil)
	h.do("DELETE", "/api/notifications/"+n.ID, nil, 204, nil)
	var ns []domain.Notification
	h.do("GET", "/api/notifications", nil, 200, &ns)
	if len(ns) != 0 {
		t.Fatal("deleted note is listed")
	}
	h.do("POST", "/api/deleted/notification/"+n.ID+"/restore", nil, 200, nil)
	h.do("POST", "/api/notifications/read", map[string]any{"ids": []string{n.ID}}, 204, nil)
	h.do("POST", "/api/notifications/unread", map[string]any{"ids": []string{n.ID}}, 204, nil)
	h.do("GET", "/api/notifications", nil, 200, &ns)
	if len(ns) != 1 || ns[0].Read {
		t.Fatalf("notes %+v", ns)
	}
}

func TestDeletedGroupComesBack(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	a, b := h.createBot("Ada", nil), h.createBot("Bob", nil)
	var g domain.Group
	h.do("POST", "/api/groups", map[string]any{"memberIds": []string{a.ID, b.ID}}, 201, &g)
	h.do("DELETE", "/api/groups/"+g.ID, nil, 204, nil)
	h.do("DELETE", "/api/bots/"+b.ID, nil, 204, nil)
	var res domain.RestoreResult
	h.do("POST", "/api/deleted/group/"+g.ID+"/restore", nil, 200, &res)
	if res.Note == "" {
		t.Fatal("the user must hear that a bot is missing")
	}
	h.do("GET", "/api/groups/"+g.ID, nil, 200, &g)
	if strings.Join(g.MemberIDs, ",") != a.ID {
		t.Fatalf("members %v", g.MemberIDs)
	}
	h.do("PATCH", "/api/groups/"+g.ID, map[string]any{"memberIds": []string{}}, 400, nil) // only deleting the bot empties a group
	// The last member goes: the group goes and comes back with it.
	h.do("DELETE", "/api/bots/"+a.ID, nil, 204, nil)
	h.do("GET", "/api/groups/"+g.ID, nil, 404, nil)
	h.do("POST", "/api/deleted/bot/"+a.ID+"/restore", nil, 200, nil)
	h.do("GET", "/api/groups/"+g.ID, nil, 200, nil)
}

func TestDuplicateBot(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	a := h.createBot("Ada", map[string]any{"instructions": "Be brief.", "role": "Writer", "approvalPreset": "careful"})
	h.do("POST", "/api/bots/"+a.ID+"/memories", map[string]any{"content": "likes tea"}, 201, nil)
	h.do("POST", "/api/approval-rules", map[string]any{"botId": a.ID, "action": "allow", "match": map[string]any{"kind": "fetch"}}, 201, nil)
	var x domain.Secret
	h.do("POST", "/api/secrets", map[string]any{"name": "KEY", "value": "abcdefgh", "botIds": []string{a.ID}}, 201, &x)
	var c, d domain.Bot
	h.do("POST", "/api/bots/"+a.ID+"/duplicate", map[string]any{}, 201, &c)
	h.do("POST", "/api/bots/"+a.ID+"/duplicate", map[string]any{"memory": true}, 201, &d)
	if c.Name != "Ada copy" || d.Name != "Ada copy 2" || c.Instructions != "Be brief." || c.ApprovalPreset != "careful" || c.ThreadID == a.ThreadID {
		t.Fatalf("copies %+v %+v", c, d)
	}
	for id, want := range map[string]int{c.ID: 0, d.ID: 1} {
		var ms []domain.Memory
		h.do("GET", "/api/bots/"+id+"/memories", nil, 200, &ms)
		if len(ms) != want {
			t.Fatalf("memories %d, want %d", len(ms), want)
		}
	}
	var rules []domain.ApprovalRule
	h.do("GET", "/api/approval-rules", nil, 200, &rules)
	var xs []domain.Secret
	h.do("GET", "/api/secrets", nil, 200, &xs)
	if len(rules) != 3 || len(xs[0].BotIDs) != 3 {
		t.Fatalf("rules %d, secret bots %v", len(rules), xs[0].BotIDs)
	}
}

// A one-time run that was missed for days does not start when its routine
// comes back; one missed by seconds (a quick undo) does.
func TestRestoredOnceRoutine(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	for _, late := range []time.Duration{48 * time.Hour, 5 * time.Second} {
		var r domain.Routine
		h.do("POST", "/api/routines", map[string]any{"botId": b.ID, "name": "Once", "prompt": "Look.", "enabled": true,
			"triggers": []map[string]any{{"type": "schedule", "schedule": map[string]any{"type": "once", "at": time.Now().Add(time.Hour)}}}}, 201, &r)
		h.do("DELETE", "/api/routines/"+r.ID, nil, 204, nil)
		at := time.Now().Add(-late)
		tr := r.Triggers[0]
		tr.State.NextRunAt = &at
		if err := h.app.Store.UpdateTriggerState(context.Background(), tr.ID, false, tr.State, time.Now()); err != nil {
			t.Fatal(err)
		}
		h.do("POST", "/api/deleted/routine/"+r.ID+"/restore", nil, 200, nil)
		time.Sleep(150 * time.Millisecond)
		var runs []domain.RoutineRun
		h.do("GET", "/api/routines/"+r.ID+"/runs", nil, 200, &runs)
		if want := late < time.Minute; (len(runs) == 1) != want {
			t.Fatalf("%v late: %d runs", late, len(runs))
		}
	}
}

func TestGetItem(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	items := h.say(b, "hello")
	var it domain.Item
	h.do("GET", "/api/items/"+items[0].ID, nil, 200, &it)
	if it.ThreadID != b.ThreadID || it.Seq != items[0].Seq {
		t.Fatalf("item %+v", it)
	}
	h.do("GET", "/api/items/nope", nil, 404, nil)
}
