package acorntools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/memory"
	"acorn/internal/outside"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/tools"
)

func say(t *testing.T, a *app.App, ctx context.Context, b domain.Bot, s string) domain.Item {
	t.Helper()
	it, err := a.Engine.SendUserMessage(ctx, b.ID, engine.MessageInput{Text: s})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "turn", func() bool {
		items, _, _ := a.Store.ListItems(ctx, b.ThreadID, 0, 0, 200)
		n := len(items)
		return n > 0 && items[n-1].Kind == domain.KindTurnSummary && items[n-1].Seq > it.Seq
	})
	return it
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no " + what)
		}
	}
}

// The user says "forget the door code": it is gone from all that the bot
// reads, and the user's own messages stay.
func TestForgetEverywhere(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var a *app.App
	var answer tools.Result
	f := &fakeruntime.Factory{Script: func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "forget the door code") {
			ts, _ := a.Tools.ToolsFor(ctx, r.Config().BotID)
			raw, _ := json.Marshal(map[string]any{"words": []string{"5093"}, "messages": []int64{1, 4}})
			var err error
			if answer, err = find(ts, "forget_everywhere").Handler(ctx, tools.Call{BotID: r.Config().BotID, Args: raw}); err != nil {
				return runtime.TurnResult{}, err
			}
			r.Say("Done, 5093 is gone.")
			return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
		}
		return fakeruntime.Echo(ctx, r, req)
	}}
	a, err := app.New(ctx, app.Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Factories: []runtime.Factory{f}})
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
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Door code: 5093. Bin day: Monday", "kind": "core"})
	call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Old note with 5093"})
	list, _ := a.Memory.List(ctx, b.ID, "old note")
	_ = a.Memory.Delete(ctx, list[0].ID)
	if err := a.Store.PutWork(ctx, domain.WorkItem{ID: "w1", BotID: b.ID, What: "Give Ben the code 5093", State: domain.WorkOpen, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	ots, _ := a.Tools.ToolsFor(ctx, o.ID)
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
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	save, all, one := find(ts, "memory_save"), find(ts, "forget_everywhere"), find(ts, "memory_forget")
	info := approvals.TurnInfo{Session: b.ID, UserSaid: []string{"My landlord is Mr Okafor."}}
	a.Approvals.Safety.Turn = func(context.Context, string, string, string) approvals.TurnInfo { return info }
	asked, says := 0, `{"decision":"deny","reason":"The user did not ask."}`
	a.Approvals.Safety.Ask = func(_ context.Context, x, y, z string) (string, string, error) {
		asked++
		if s := x + y + z; strings.Contains(s, "Forget: Okafor") && !strings.Contains(s, "The landlord is Mr Okafor") {
			t.Errorf("the check does not see what the word is about:\n%s", s)
		}
		return says, "test", nil
	}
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
	info = approvals.TurnInfo{Session: b.ID, Job: "Forget Okafor", JobFrom: approvals.JobOfUser}
	if r := call(t, ctx, all, b.ID, words); !r.IsError {
		t.Fatal(text(r))
	}
	kept("a routine")

	// The user asks, in the message before the last or in the last.
	info = approvals.TurnInfo{Session: b.ID, UserSaid: []string{"Bitte lösch den Vermieter", "ja, genau den"}}
	asked, says = 0, `{"decision":"allow","reason":"The user asked."}`
	if r := call(t, ctx, all, b.ID, words); r.IsError || asked != 1 {
		t.Fatalf("%s, %d", text(r), asked)
	}
	if m, _ := a.Memory.Get(ctx, id); m.Content != "The landlord is Mr "+memory.Gone {
		t.Fatalf("%+v", m)
	}
}

func TestForgetAsksBackForCommonWords(t *testing.T) {
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	a.Approvals.Safety.Turn = func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: b.ID, UserSaid: []string{"Forget Berlin"}}
	}
	for i := range 13 {
		call(t, ctx, find(ts, "memory_save"), b.ID, map[string]any{"content": "Berlin " + strings.Repeat("x", i+1)})
	}
	all := find(ts, "forget_everywhere")
	for _, w := range []string{"Berlin", "a", "..."} {
		raw, _ := json.Marshal(map[string]any{"words": []string{w}})
		if r, err := all.Handler(ctx, tools.Call{BotID: b.ID, Args: raw}); err == nil && !r.IsError {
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
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	a.Approvals.Safety.Turn = func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: b.ID, UserSaid: []string{"Forget that"}}
	}
	say(t, a, ctx, b, "Nina is expecting a girl")
	say(t, a, ctx, b, "The secret of Nina: girl, and the name")
	say(t, a, ctx, b, "Bread is out")
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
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
	a, ctx := setup(t)
	b := mkBot(t, a, ctx, "Mem", domain.BotPermissions{})
	a.Approvals.Safety.Turn = func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: b.ID, UserSaid: []string{"Forget that"}}
	}
	it := say(t, a, ctx, b, "I ride the red \"bike\" to work now.\nIts lock opens with 7164, that is \"easy\"")
	file := filepath.Join(a.Files.BotDir(b.Handle), "agent-private", "s.jsonl")
	_ = os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.WriteFile(file, append(domain.MustJSON(map[string]string{"t": "He said: " + domain.Deref(it.Text)}), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	out := text(call(t, ctx, find(ts, "forget_everywhere"), b.ID, map[string]any{"messages": []int64{it.Seq}}))
	if !strings.Contains(out, "call again with it in words") {
		t.Fatal(out)
	}
	until(t, "clean file", func() bool {
		s, _ := os.ReadFile(file)
		return json.Valid(s) && !strings.Contains(string(s), "7164") && !strings.Contains(string(s), "bike") && strings.Contains(string(s), "He said")
	})
}
