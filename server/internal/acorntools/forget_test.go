package acorntools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/memory"
	"acorn/internal/outside"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/tools"
)

// The user says "forget the door code": it is gone from all that the bot
// reads, and the user's own messages stay.
func TestForgetEverywhere(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	var a *app.App
	var answer tools.Result
	f := &fakeruntime.Factory{Script: func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "forget the door code") {
			ts, _ := a.BotTools.ToolsFor(ctx, r.Config().BotID)
			raw, _ := json.Marshal(map[string]any{"words": []string{"5093"}, "messages": []int64{1, 4}})
			var err error
			if answer, err = find(ts, "forget_everywhere").Handler(ctx, tools.Call{Session: domain.ChatSession(r.Config().BotID), Args: raw}); err != nil {
				return runtime.TurnResult{}, err
			}
			r.Say("Done, 5093 is gone.")
			return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
		}
		return fakeruntime.Echo(ctx, r, req)
	}}
	a, err := app.New(ctx, app.Options{DataDir: storetest.Dir(t), Sealer: store.NewDevSealer(), Factories: []runtime.Factory{f}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); a.Engine.Stop(); a.Close() })
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	o := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})

	say(t, a, ctx, b, "Four digits, the first is a five, and they open the front door")
	mine := say(t, a, ctx, b, "The door code is 5093, and the bin goes out on Monday")
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Door code: 5093. Bin day: Monday", "kind": "core"})
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Old note with 5093"})
	list, _ := a.Memory.List(ctx, b.ID, "old note")
	_ = a.Memory.Forget(ctx, list[0].ID)
	if err := a.Store.PutWork(ctx, domain.WorkItem{ID: "w1", BotID: b.ID, What: "Give Ben the code 5093", State: domain.WorkOpen, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	ots, _ := a.BotTools.ToolsFor(ctx, o.ID)
	call(t, ctx, find(ots, "memory_save"), o.ID, map[string]any{"content": "Ada says 5093"})
	sum := "The user gave the code 5093."
	if err := a.Writer.Create(ctx, &domain.Item{ThreadID: b.ThreadID, Kind: domain.KindCompaction, Text: &sum, Status: domain.ItemDone}); err != nil {
		t.Fatal(err)
	}
	home := a.Files.HomeDir(b.Handle)
	session := filepath.Join(a.Files.BotDir(b.Handle), "agent-private", ".claude", "projects", "x", "s.jsonl")
	review := filepath.Join(filepath.Dir(filepath.Dir(a.Files.BotDir(b.Handle))), "review", "agent-private", "r.jsonl")
	for p, s := range map[string]string{
		filepath.Join(home, "CLAUDE.md"):        "# Notes\n- door 5093\n- bin Monday\n",
		filepath.Join(home, "door.py"):          "code = '5093'\n",
		filepath.Join(home, "uploads", "a.txt"): "5093",
		review:                                  "{\"text\":\"5093\"}\n",
		session:                                 `{"text":"the code is\n5093"}` + "\n",
	} {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	old := f.Last()

	say(t, a, ctx, b, "Please forget the door code")
	out := text(answer)
	if answer.IsError || strings.Contains(out, "5093") {
		t.Fatal(out)
	}
	for _, want := range []string{"Bin day: Monday", "CLAUDE.md", "door.py", filepath.Join("uploads", "a.txt"), "@" + o.Handle, "stay as they are"} {
		if !strings.Contains(out, want) {
			t.Errorf("the answer lacks %q:\n%s", want, out)
		}
	}
	until(t, "clean session file", func() bool { return !strings.Contains(read(session)+read(review), "5093") })
	if !json.Valid([]byte(read(session))) {
		t.Fatal(read(session))
	}
	if !old.Closed() {
		t.Fatal("the session that knows it goes on")
	}
	if s := read(filepath.Join(home, "CLAUDE.md")); strings.Contains(s, "5093") || !strings.Contains(s, "bin Monday") {
		t.Fatal(s)
	}
	if !strings.Contains(read(filepath.Join(home, "door.py")), "5093") || read(filepath.Join(home, "uploads", "a.txt")) != "5093" {
		t.Fatal("programs and uploads are only named")
	}

	// The next session starts from the chat, and nothing in it has the code.
	say(t, a, ctx, b, "What is the door code?")
	ps := f.Last().Prompts()
	seen := string(domain.MustJSON(ps[len(ps)-1])) + f.Last().Config().SystemPrompt
	if strings.Contains(seen, "5093") || strings.Contains(seen, "first is a five") || !strings.Contains(seen, "bin goes out on Monday") {
		t.Fatal(seen)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"search_history", map[string]any{"query": "5093"}},
		{"search_history", map[string]any{"query": "door code"}},
		{"search_history", map[string]any{"query": "five front door"}},
		{"read_history", map[string]any{"seq": 1, "after": 50}},
		{"memory_search", map[string]any{"query": "5093 door code"}},
	} {
		if out := text(call(t, ctx, find(ts, c.tool), b.ID, c.args)); strings.Contains(strings.ReplaceAll(out, `"5093"`, ""), "5093") || strings.Contains(out, "first is a five") {
			t.Errorf("%s %v:\n%s", c.tool, c.args, out)
		}
	}
	if w, _ := a.Store.Work(ctx, "w1"); strings.Contains(w.What, "5093") {
		t.Error(w.What)
	}
	if m, _ := a.Store.Item(ctx, mine.ID); !strings.Contains(domain.Deref(m.Text), "5093") {
		t.Error("the user's message was changed")
	}
	n := 0
	_, _ = a.Store.Wipe(ctx, b.ID, func(s string) (string, bool) {
		if strings.Contains(s, "5093") {
			n++
		}
		return s, false
	})
	if n != 0 {
		t.Errorf("%d texts still have it, perhaps in the bin", n)
	}

	// An old mail must not bring it back; the user can.
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "The neighbour writes: code 5093"})
	if l, _ := a.Memory.List(ctx, b.ID, "neighbour"); len(l) != 1 || strings.Contains(l[0].Content, "5093") {
		t.Fatalf("%+v", l)
	}
	say(t, a, ctx, b, "The code of the garage is 5093")
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Garage code: 5093"})
	if l, _ := a.Memory.List(ctx, b.ID, "garage"); len(l) != 1 || !strings.Contains(l[0].Content, "5093") {
		t.Fatalf("%+v", l)
	}
}

func TestOnlyTheUserMakesABotForget(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	save, all, one := find(ts, "memory_save"), find(ts, "forget_everywhere"), find(ts, "memory_forget")
	info := approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{"My landlord is Mr Okafor."}}
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo { return info })
	asked, says := 0, `{"decision":"deny","reason":"The user did not ask."}`
	approvalstest.Ask(a.Approvals, func(_ context.Context, _, z string) (string, string, error) {
		asked++
		if strings.Contains(z, "Forget: Okafor") && !strings.Contains(z, "The landlord is Mr Okafor") {
			t.Errorf("the check does not see what the word is about:\n%s", z)
		}
		return says, "test", nil
	})
	call(t, ctx, save, b.ID, map[string]any{"content": "The landlord is Mr Okafor"})
	l, _ := a.Memory.List(ctx, b.ID, "")
	id := l[0].ID
	kept := func(when string) {
		t.Helper()
		if m, err := a.Memory.Get(ctx, id); err != nil || !strings.Contains(m.Content, "Okafor") {
			t.Fatalf("%s: %+v %v", when, m, err)
		}
	}
	words := map[string]any{"words": []string{"Okafor"}}

	// A mail says it, the user asked for something else.
	a.Approvals.MarkOutside(ctx, outside.Source{Kind: "mail", Label: "Email", BotID: b.ID})
	info.UserSaid = []string{"Read me the new mail please"}
	if r := call(t, ctx, all, b.ID, words); !r.IsError || asked != 1 {
		t.Fatalf("%s, %d", text(r), asked)
	}
	kept("a mail asks")
	call(t, ctx, one, b.ID, map[string]any{"id": id})
	kept("a mail asks for one note")
	info.UserSaid = []string{"Delete the old mails please"}
	asked = 0
	if r := call(t, ctx, all, b.ID, map[string]any{"words": []string{"Okafor"}, "sure": true}); !r.IsError || asked != 1 {
		t.Fatalf("%s, %d", text(r), asked)
	}
	kept("the user deletes something else, and a mail asks")

	// A run that nobody watches, whatever its job says.
	info = approvals.TurnInfo{Session: domain.ChatSession(b.ID), Job: "Forget Okafor", JobFrom: approvals.JobOfUser}
	if r := call(t, ctx, all, b.ID, words); !r.IsError {
		t.Fatal(text(r))
	}
	kept("a routine")

	// The user asks, in the message before the last or in the last.
	info = approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{"Bitte lösch den Vermieter", "ja, genau den"}}
	asked, says = 0, `{"decision":"allow","reason":"The user asked."}`
	if r := call(t, ctx, all, b.ID, words); r.IsError || asked != 1 {
		t.Fatalf("%s, %d", text(r), asked)
	}
	if m, _ := a.Memory.Get(ctx, id); m.Content != "The landlord is Mr "+memory.Gone {
		t.Fatalf("%+v", m)
	}
}

func TestForgetAsksBackForCommonWords(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{"Forget Berlin"}}
	})
	for i := range 13 {
		call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Berlin " + strings.Repeat("x", i+1)})
	}
	all := find(ts, "forget_everywhere")
	for _, w := range []string{"Berlin", "a", "..."} {
		raw, _ := json.Marshal(map[string]any{"words": []string{w}})
		if r, err := all.Handler(ctx, tools.Call{Session: domain.ChatSession(b.ID), Args: raw}); err == nil && !r.IsError {
			t.Fatalf("%q: %s", w, text(r))
		}
	}
	if l, _ := a.Memory.List(ctx, b.ID, "Berlin"); len(l) == 0 {
		t.Fatal("gone")
	}
	if r := call(t, ctx, all, b.ID, map[string]any{"words": []string{"Berlin"}, "sure": true}); r.IsError {
		t.Fatal(text(r))
	}
	if l, _ := a.Memory.List(ctx, b.ID, "Berlin"); len(l) != 0 {
		t.Fatalf("%+v", l)
	}
}

// A phrase does not cover what was said in other words: the bot is shown it.
func TestForgetShowsWhatAPhraseLeaves(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{"Forget that"}}
	})
	say(t, a, ctx, b, "Nina is expecting a girl")
	say(t, a, ctx, b, "The secret of Nina: girl, and the name")
	say(t, a, ctx, b, "Bread is out")
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	out := text(call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"words": []string{"expecting a girl"}}))
	if !strings.Contains(out, "The secret of Nina: girl") || strings.Contains(out, "Bread") || strings.Contains(out, "expecting a girl") {
		t.Fatal(out)
	}
	out = text(call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"words": []string{"girl"}}))
	if strings.Contains(out, "secret of Nina") {
		t.Fatal(out)
	}
}

// Hidden as a whole: also the old session files lose the message.
func TestForgetAMessage(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{"Forget that"}}
	})
	it := say(t, a, ctx, b, "I ride the red \"bike\" to work now.\nIts lock opens with 7164, that is \"easy\"")
	file := filepath.Join(a.Files.BotDir(b.Handle), "agent-private", "s.jsonl")
	_ = os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.WriteFile(file, append(domain.MustJSON(map[string]string{"t": "He said: " + domain.Deref(it.Text)}), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	out := text(call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"messages": []int64{it.Seq}}))
	if !strings.Contains(out, "call again with it in words") {
		t.Fatal(out)
	}
	until(t, "clean file", func() bool {
		s, _ := os.ReadFile(file)
		return json.Valid(s) && !strings.Contains(string(s), "7164") && !strings.Contains(string(s), "bike") && strings.Contains(string(s), "He said")
	})
}

// Page data and page titles stay as they are, for the user. The bot reads
// them without what it was told to forget, also in the list of changes.
func TestPagesDoNotGiveBackWhatIsForgotten(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	userAsks(a, b, "Forget the door code")
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	use := func(tool string, args map[string]any) string {
		t.Helper()
		return text(call(t, ctx, find(ts, tool), b.ID, args))
	}
	use("page_write", map[string]any{"name": "home", "title": "Home, code 5093", "content": "# Home"})
	use("data_create", map[string]any{"page": "home", "name": "codes", "columns": []any{map[string]any{"name": "What"}, map[string]any{"name": "Code"}, map[string]any{"name": "Like 5093"}},
		"rows": []any{map[string]any{"What": "Bike", "Code": "1"}}})
	use("data_add", map[string]any{"page": "home", "rows": []any{map[string]any{"What": "Door 5093", "Code": "5093"}}})
	pg, _ := a.Store.PageByName(ctx, b.ID, "home")
	table, rows, _ := a.Store.CollectionRows(ctx, pg.ID, "codes")
	bike, door := rows[0].ID, rows[1].ID
	use("data_update", map[string]any{"page": "home", "rows": []any{map[string]any{"id": bike, "set": map[string]any{"Code": "5093"}}}})
	if out := use("data_changes", map[string]any{"page": "home"}); !strings.Contains(out, "5093") {
		t.Fatalf("the changes do not show the value before: %s", out)
	}
	chs, err := a.Store.CollectionChanges(ctx, table.ID, store.ChangeFilter{Limit: 1})
	if err != nil || len(chs) != 1 {
		t.Fatal(chs, err)
	}
	if r := call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"words": []string{"5093"}}); r.IsError {
		t.Fatal(text(r))
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"data_changes", map[string]any{"page": "home"}, "Code of"},
		{"data_query", map[string]any{"page": "home"}, "Bike"},
		{"page_list", map[string]any{}, "home"},
		{"page_read", map[string]any{"name": "home"}, "# Home"},
		{"data_update", map[string]any{"page": "home", "rows": []any{map[string]any{"id": door, "set": map[string]any{"Code": "7"}}}}, "Set Code of"},
		{"data_columns", map[string]any{"page": "home", "title": "Numbers"}, "Now: "},
		{"data_undo", map[string]any{"page": "home", "change": chs[0].ID}, "Undid"},
		{"data_delete", map[string]any{"page": "home", "ids": []string{door}}, "data_undo with change"},
	} {
		if out := use(c.tool, c.args); strings.Contains(out, "5093") || !strings.Contains(out, c.want) {
			t.Errorf("%s: %s", c.tool, out)
		}
	}
}

// device is a Mac that has one thing with a title and does all it is told.
type device struct{ title string }

func (device) Online(string) bool { return true }
func (d device) Do(context.Context, string, string, string, string, any, time.Duration) (json.RawMessage, error) {
	return domain.MustJSON(map[string]string{"id": "X", "title": d.title, "start": "2026-03-05T13:00:00Z", "end": "2026-03-05T13:45:00Z"}), nil
}

// A routine, an event and a reminder stay as they are, for the user. A tool that
// changes or deletes one names it to the bot without what is forgotten.
func TestChangesDoNotGiveBackWhatIsForgotten(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	mac := device{title: "Test door 5093"}
	a.Apple.Sender, a.Apple.Presence = mac, mac
	now := domain.Now()
	if err := a.Store.CreateDevice(ctx, domain.Device{ID: "mac", Name: "MacBook", Platform: "macos", CreatedAt: now, LastSeenAt: now}, "hash"); err != nil {
		t.Fatal(err)
	}
	a.Apple.HandleStatus(ctx, "mac", json.RawMessage(`{"kinds":{"calendar":{"on":true,"permission":"granted"},"reminders":{"on":true,"permission":"granted"}}}`))
	b := mkBotWith(t, a, ctx, "Mem", domain.BotPermissions{Shell: true}, domain.PresetAutonomous)
	if err := a.Apple.SetGrants(ctx, b.ID, []string{"calendar", "reminders"}); err != nil {
		t.Fatal(err)
	}
	userAsks(a, b, "Forget the door code")
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	use := func(tool string, args map[string]any) string {
		t.Helper()
		return text(call(t, ctx, find(ts, tool), b.ID, args))
	}
	deleted := func(tool, id string) string { // always asks
		t.Helper()
		return text(during(t, a, ctx, b, tool, map[string]any{"id": id}, func(r domain.ApprovalRequest) {
			decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionAllowOnce})
		}))
	}
	id := regexp.MustCompile(`"id":"([^"]+)"`)
	event := use("calendar_event_create", map[string]any{"title": mac.title, "start": "2026-03-05T13:00"})
	reminder := use("reminder_create", map[string]any{"title": mac.title})
	routine := use("routine_create", map[string]any{"name": "Doors", "prompt": "Look.",
		"triggers": []any{map[string]any{"type": "watch", "watch": map[string]any{"kind": "file", "path": "door-5093.txt"}}}})
	for _, out := range []string{event, reminder, routine} {
		if !strings.Contains(out, "5093") {
			t.Fatalf("not stored: %s", out)
		}
	}
	rs, err := a.Routines.List(ctx, b.ID)
	if err != nil || len(rs) != 1 {
		t.Fatal(rs, err)
	}
	if r := call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"words": []string{"5093"}}); r.IsError {
		t.Fatal(text(r))
	}
	for _, c := range []struct{ out, want string }{
		{use("routine_update", map[string]any{"id": rs[0].ID, "notify": "never"}), "When door-"},
		{deleted("calendar_event_delete", id.FindStringSubmatch(event)[1]), `Deleted: "Test door`},
		{deleted("reminder_delete", id.FindStringSubmatch(reminder)[1]), `Deleted the reminder "Test door`},
	} {
		if strings.Contains(c.out, "5093") || !strings.Contains(c.out, c.want) {
			t.Errorf("want %q without the code: %s", c.want, c.out)
		}
	}
}

// Message numbers from search_history in a group are those of the group's
// thread. The bot's own chat can have another message with the same number.
func TestForgetInAGroupLeavesTheOwnChatAlone(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	o := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	g, err := a.Groups.Create(ctx, domain.GroupInput{MemberIDs: []string{b.ID, o.ID}})
	if err != nil {
		t.Fatal(err)
	}
	mine := say(t, a, ctx, b, "The boat leaves at nine from the old harbor")
	userAsks(a, b, "Forget what I wrote about the surgery")
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	inGroup := func(args map[string]any) tools.Result {
		c := toolCall(b.ID, args)
		c.Session = domain.GroupSession(b.ID, g.ID)
		r, err := find(ts, "forget_everywhere").Handler(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := inGroup(map[string]any{"messages": []int64{mine.Seq}}); !r.IsError || !strings.Contains(text(r), "in words") {
		t.Errorf("messages in a group: %s", text(r))
	}
	if out := text(call(t, ctx, find(ts, "read_history"), b.ID, map[string]any{"seq": mine.Seq})); !strings.Contains(out, "old harbor") {
		t.Errorf("the message of the own chat is hidden: %s", out)
	}
	if r := inGroup(map[string]any{"words": []string{"surgery"}}); r.IsError {
		t.Errorf("words in a group: %s", text(r))
	}
}

// seenByTheCheck makes the safety check say no and keeps what it was shown.
func seenByTheCheck(a *app.App) *string {
	saw := new(string)
	approvalstest.Ask(a.Approvals, func(_ context.Context, _, prompt string) (string, string, error) {
		*saw = prompt
		return `{"decision":"deny","reason":"No."}`, "test", nil
	})
	return saw
}

// The newest notes with a word are shown to the safety check. It is told how
// many more lose the word, too.
func TestTheCheckIsToldOfNotesItDoesNotSee(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	userAsks(a, b, "Forget the old lunches with Okafor")
	saw := seenByTheCheck(a)
	at := domain.Now().Add(-time.Hour)
	for i := range 14 {
		m := domain.Memory{ID: domain.NewID(), BotID: &b.ID, Kind: domain.MemoryFact, Source: domain.SourceBot,
			Content: fmt.Sprintf("Lunch number %d with Okafor", i), CreatedAt: at, UpdatedAt: at.Add(time.Duration(i) * time.Minute)}
		if err := a.Store.CreateMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	a.Approvals.MarkOutside(ctx, outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"words": []string{"Okafor"}})
	if !strings.Contains(*saw, "Lunch number 13 ") || !strings.Contains(*saw, "Lunch number 2 ") || strings.Contains(*saw, "Lunch number 1 ") ||
		!strings.Contains(*saw, "Not shown: 2 more notes with “Okafor”") {
		t.Errorf("the check saw:\n%s", *saw)
	}
}

// In a long note the safety check sees the sentence that the bot loses, and
// not only how the note starts.
func TestTheCheckSeesThePlaceOfTheWord(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	userAsks(a, b, "Forget the old lunches with Okafor")
	saw := seenByTheCheck(a)
	note := strings.Repeat("Lunch was nice and the soup was warm. ", 30) + "The rent goes to Mr Okafor, he has the only key of the cellar."
	if _, err := a.Memory.Tell(ctx, memory.Said{BotID: b.ID, Kind: domain.MemoryFact, Content: note}); err != nil {
		t.Fatal(err)
	}
	a.Approvals.MarkOutside(ctx, outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"words": []string{"Okafor"}})
	if !strings.Contains(*saw, "the only key of the cellar") || !strings.Contains(*saw, "a note of ") {
		t.Errorf("the check saw:\n%s", *saw)
	}
}
