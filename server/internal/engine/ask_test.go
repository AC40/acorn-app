package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

// An agent gives up on a slow call while its turn goes on: the card stays,
// and the answer reaches the bot as a message.
func TestLateAnswerReachesTheBot(t *testing.T) {
	tc := runtime.ToolCall{ID: "t1", Title: "Deploy", Kind: "delete", Input: json.RawMessage(`{"command":"deploy now"}`)}
	release := make(chan struct{})
	first := true
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if !first {
			return fakeruntime.Echo(ctx, r, req)
		}
		first = false
		// Long enough for the card to be written, also on a busy machine.
		short, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		r.Host().RequestPermission(short, runtime.PermissionRequest{ToolCall: tc,
			Options: []runtime.PermissionOption{{ID: "allow", Kind: "allow_once"}, {ID: "reject", Kind: "reject_once"}}})
		select {
		case <-release:
		case <-ctx.Done():
			return runtime.TurnResult{}, ctx.Err()
		}
		r.Say("waiting")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "waiting"}, nil
	})
	b := e.bot("lou", domain.BotPermissions{})
	e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "deploy"})
	var ps []domain.ApprovalRequest
	e.waitFor("card", func() bool { ps, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10); return len(ps) == 1 })
	time.Sleep(1100 * time.Millisecond) // the call has given up
	r, _ := e.store.ApprovalRequest(e.ctx, ps[0].ID)
	if r.State != domain.ApprovalPending {
		t.Fatalf("the card ended with its call: %s", r.State)
	}
	if _, err := e.appr.Decide(e.ctx, r.ID, domain.DecisionAllowOnce, "", "dev"); err != nil {
		t.Fatal(err)
	}
	close(release)
	e.waitFor("the bot is told", func() bool {
		for _, p := range e.fake.Last().Prompts() {
			if s := fakeruntime.PromptText(p); strings.Contains(s, "has now allowed it") && strings.Contains(s, "exactly the same call") {
				return true
			}
		}
		return false
	})
	e.waitFor("idle", func() bool { return e.idle(b) })
}

// The same in a background task: the task that asked goes on with the answer,
// also when it had ended, and the bot's own chat is left alone.
func TestLateAnswerReachesTheTask(t *testing.T) {
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a GIVEUP")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("the task ended with its card open", func() bool { return te.states(b) == "done" && len(te.woken()) == 1 && te.idle(b) })
	ps, _ := te.store.ApprovalRequests(te.ctx, domain.ApprovalPending, 10)
	if len(ps) != 1 || ps[0].ThreadID != te.all(b)[0].ThreadID {
		t.Fatalf("cards %+v", ps)
	}
	if _, err := te.appr.Decide(te.ctx, ps[0].ID, domain.DecisionAllowOnce, "", "test"); err != nil {
		t.Fatal(err)
	}
	te.waitFor("the task went on and the bot read it", func() bool {
		return te.states(b) == "done" && domain.Deref(te.all(b)[0].Result) == "did it after the late yes" && len(te.woken()) == 2
	})
	for _, p := range te.crew.mains() {
		if strings.Contains(p, "has now allowed it") {
			t.Fatalf("the chat got the answer of the task: %q", p)
		}
	}
}

func TestAskAgainInATask(t *testing.T) {
	te := newTaskEnv(t, map[string]engine.TaskStart{
		"split":   {Specs: prompts("a ASK")},
		"command": {Specs: []domain.TaskSpec{{Title: "Mark", Command: "echo made"}}},
	}, nil)
	te.appr.DefaultTimeout = 100 * time.Millisecond
	b := te.bot("ada", taskPerms)
	b.ApprovalPreset = domain.PresetCareful
	if err := te.store.UpdateBot(te.ctx, b); err != nil {
		t.Fatal(err)
	}
	expired := func(task domain.Task) domain.ApprovalRequest {
		t.Helper()
		items, _ := te.store.ItemsByKind(te.ctx, task.ThreadID, []string{domain.KindApproval}, 0, 10)
		if len(items) != 1 {
			t.Fatalf("%d cards", len(items))
		}
		var r domain.ApprovalRequest
		if err := json.Unmarshal(items[0].Data, &r); err != nil || r.State != domain.ApprovalExpired {
			t.Fatalf("card %+v %v", r, err)
		}
		return r
	}
	te.say(b, "split")
	te.waitFor("expired", func() bool { return len(te.woken()) == 1 && te.idle(b) })
	r := expired(te.all(b)[0])
	if _, err := te.eng.AskAgain(te.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	te.waitFor("the task asked again and the bot read it", func() bool {
		return domain.Deref(te.all(b)[0].Result) == "asked once more" && len(te.woken()) == 2 && te.idle(b)
	})

	// A command cannot read messages: it starts again and asks anew.
	te.say(b, "command")
	te.waitFor("the command failed", func() bool { return te.states(b) == "done,failed" && te.idle(b) })
	r = expired(te.all(b)[1])
	te.appr.DefaultTimeout = 5 * time.Second
	if _, err := te.eng.AskAgain(te.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	te.waitFor("a new card", func() bool { return te.states(b) == "done,waiting" })
	if _, err := te.appr.Decide(te.ctx, *te.all(b)[1].ApprovalID, domain.DecisionAllowOnce, "", "test"); err != nil {
		t.Fatal(err)
	}
	te.waitFor("the command ran", func() bool { return te.states(b) == "done,done" })
	if out := domain.Deref(te.all(b)[1].Result); out != "made" {
		t.Fatalf("result %q", out)
	}
	for _, p := range te.crew.mains() {
		if strings.Contains(p, "before I could answer") && !strings.Contains(p, "tasks have ended") {
			t.Fatalf("the chat got the message for the task: %q", p)
		}
	}
}
