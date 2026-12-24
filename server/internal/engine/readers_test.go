package engine_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/tools"
)

// Who reads along while a bot works: in its own chat nobody, in a group the
// members, and for another bot that one and everybody behind it.
func TestReaders(t *testing.T) {
	var mu sync.Mutex
	var eng *engine.Engine
	names, seen := map[string]string{}, map[string]string{}
	say := func(r *fakeruntime.Runtime, text string) (runtime.TurnResult, error) {
		r.Say(text)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: text}, nil
	}
	look := func(ctx context.Context, step string, call tools.Call) {
		ids, err := eng.Readers(ctx, call)
		mu.Lock()
		defer mu.Unlock()
		var l []string
		for _, id := range ids {
			l = append(l, names[id])
		}
		if len(l) > 1 {
			slices.Sort(l[1:])
		}
		seen[step] = strings.Join(l, " ")
		if err != nil {
			seen[step] = err.Error()
		}
	}
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		in := ""
		for _, b := range req.Content {
			in += b.Text
		}
		id := r.Config().BotID
		mu.Lock()
		name := names[id]
		mu.Unlock()
		call := tools.Call{BotID: id}
		switch {
		case name == "ada" && strings.Contains(in, "relay"): // the user asked in the chat
			look(ctx, "chat", call)
			_, _ = eng.SendBotMessage(tools.WithCall(ctx, call), id, "bob", "first question", true)
		case name == "bob" && strings.Contains(in, "first question"):
			look(ctx, "asked", call)
			_, _ = eng.SendBotMessage(tools.WithCall(ctx, call), id, "cid", "second question", true)
		case name == "cid" && strings.Contains(in, "second question"):
			look(ctx, "asked by one who was asked", call)
			return say(r, "second answer")
		case name == "bob" && strings.Contains(in, "second answer"):
			look(ctx, "with the answer for another", call)
		case name == "ada" && strings.Contains(in, "first"):
			look(ctx, "with the answer for the user", call)
		}
		return say(r, "first answer")
	})
	eng = e.eng
	bots := map[string]domain.Bot{}
	for _, n := range []string{"ada", "bob", "cid", "dan"} {
		bots[n] = e.bot(n, domain.BotPermissions{})
		names[bots[n].ID] = n
	}
	if _, err := e.eng.SendUserMessage(e.ctx, bots["ada"].ID, engine.MessageInput{Text: "relay"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("all steps", func() bool { mu.Lock(); defer mu.Unlock(); return len(seen) == 5 })
	g := e.group(bots["ada"], bots["dan"])
	look(e.ctx, "group", tools.Call{BotID: bots["ada"].ID, GroupID: g.ID})
	look(e.ctx, "gone group", tools.Call{BotID: bots["ada"].ID, GroupID: "none"})
	// When nobody knows who reads along, a message to another bot stays here.
	lost := tools.WithCall(e.ctx, tools.Call{BotID: bots["ada"].ID, GroupID: "none"})
	if _, err := eng.SendBotMessage(lost, bots["ada"].ID, "dan", "from a lost group", false); err == nil || !strings.Contains(err.Error(), "not sent") {
		t.Errorf("a message from a group that is not there: %v", err)
	}
	want := map[string]string{
		"chat":                         "ada",
		"asked":                        "bob ada",
		"asked by one who was asked":   "cid ada bob",
		"with the answer for another":  "bob ada",
		"with the answer for the user": "ada",
		"group":                        "ada dan",
	}
	mu.Lock()
	defer mu.Unlock()
	for k, w := range want {
		if seen[k] != w {
			t.Errorf("%s: %q, want %q", k, seen[k], w)
		}
	}
	if !strings.Contains(seen["gone group"], "not found") {
		t.Errorf("a group that is not there: %q", seen["gone group"])
	}
}

func TestReadersOfATask(t *testing.T) {
	e := newEnv(t, nil)
	owner, worker, asker, member := e.bot("ada", domain.BotPermissions{}), e.bot("bob", domain.BotPermissions{}), e.bot("cid", domain.BotPermissions{}), e.bot("dan", domain.BotPermissions{})
	g := e.group(owner, member)
	now := domain.Now()
	task := domain.Task{ID: domain.NewID(), BatchID: domain.NewID(), OwnerID: owner.ID, WorkerID: worker.ID, GroupID: &g.ID, ThreadID: domain.NewID(), CardItemID: domain.NewID(),
		Kind: "agent", Title: "T", Prompt: "P", StartedBy: "bot", State: "running", CreatedAt: now, UpdatedAt: now, Origin: domain.TaskOrigin{FromBotID: asker.ID}}
	if err := e.store.CreateTasks(e.ctx, []domain.Task{task}); err != nil {
		t.Fatal(err)
	}
	got, err := e.eng.Readers(e.ctx, tools.Call{BotID: worker.ID, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []domain.Bot{worker, owner, asker, member} {
		if !slices.Contains(got, b.ID) {
			t.Errorf("%s is missing", b.Name)
		}
	}
	if got[0] != worker.ID || len(got) != 4 {
		t.Fatalf("%v", got)
	}
}
