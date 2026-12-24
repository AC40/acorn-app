package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

func (e *env) call(b domain.Bot, id string) (domain.Item, domain.ToolCallData) {
	for _, it := range e.items(b) {
		var d domain.ToolCallData
		if it.Kind == domain.KindToolCall && json.Unmarshal(it.Data, &d) == nil && d.ToolCallID == id {
			return it, d
		}
	}
	return domain.Item{}, domain.ToolCallData{}
}

func TestStopWorkInsideATurn(t *testing.T) {
	stopped := make(chan string, 4)
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		h := r.Host()
		h.Emit(runtime.ToolCall{ID: "c1", Title: "sleep 100", Kind: "execute", Status: "in_progress"})
		h.Emit(runtime.ToolCall{ID: "r1", Title: "Read a", Kind: "read", Status: "in_progress"})
		h.Emit(runtime.ToolCall{ID: "k1", Title: "Helper", Kind: "think", Status: "in_progress",
			Agent: &runtime.Subagent{ID: "k1", Name: "Helper", State: runtime.SubagentRunning}})
		h.Emit(runtime.ToolCall{ID: "k2", Title: "Other", Kind: "think", Status: "in_progress",
			Agent: &runtime.Subagent{ID: "k2", Name: "Other", State: runtime.SubagentRunning}})
		for range 2 {
			switch id := <-stopped; id {
			case "c1":
				h.Emit(runtime.ToolCall{ID: "c1", Status: "failed", Output: "exit 143"})
			case "k1":
				h.Emit(runtime.ToolCall{ID: "k1", Status: "failed", Agent: &runtime.Subagent{ID: "k1", Name: "Helper", State: runtime.SubagentStopped}})
			}
		}
		h.Emit(runtime.ToolCall{ID: "r1", Status: "completed"})
		r.Say("went on")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "went on"}, nil
	})
	e.fake.OnStop = func(id string) error { stopped <- id; return nil }
	b := e.bot("ana", domain.BotPermissions{Shell: true})
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the calls", func() bool { it, _ := e.call(b, "k2"); return it.ID != "" })

	read, d := e.call(b, "r1")
	if d.CanStop || d.StartedAt == nil {
		t.Fatalf("%+v", d)
	}
	cmd, d := e.call(b, "c1")
	if !d.CanStop || d.EndedAt != nil {
		t.Fatalf("%+v", d)
	}
	if _, err := e.eng.StopWork(e.ctx, cmd.ID); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the command's end", func() bool { it, _ := e.call(b, "c1"); return it.Status == domain.ItemCancelled })
	if _, d = e.call(b, "c1"); !d.Stopped || d.CanStop || d.EndedAt == nil || domain.Deref(d.Output) != "exit 143" {
		t.Fatalf("%+v", d)
	}
	if _, err := e.eng.StopWork(e.ctx, cmd.ID); !errors.Is(err, engine.ErrWorkEnded) {
		t.Fatal(err)
	}
	if it, _ := e.call(b, "r1"); it.Status != domain.ItemStreaming || it.ID != read.ID {
		t.Fatal("the rest goes on")
	}
	kid, _ := e.call(b, "k1")
	if _, err := e.eng.StopWork(e.ctx, kid.ID); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the turn", func() bool { return e.idle(b) })
	if e.lastAssistant(b) != "went on" {
		t.Fatal("the turn went on")
	}
	if it, d := e.call(b, "k1"); it.Status != domain.ItemCancelled || d.Agent.State != runtime.SubagentStopped {
		t.Fatalf("%+v %+v", it, d.Agent)
	}
	// One that ran on when the turn ended does not show as running for ever.
	if it, d := e.call(b, "k2"); it.Status != domain.ItemDone || d.Agent.State != runtime.SubagentDetached || d.CanStop || d.EndedAt == nil {
		t.Fatalf("%+v %+v", it, d)
	}
}

func TestStopWorkThatCannot(t *testing.T) {
	leave := make(chan struct{})
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Host().Emit(runtime.ToolCall{ID: "c1", Title: "x", Kind: "execute", Status: "in_progress"})
		<-leave
		r.Host().Emit(runtime.ToolCall{ID: "c1", Status: "failed"})
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	b := e.bot("ana", domain.BotPermissions{Shell: true})
	msg, _ := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "go"})
	e.waitFor("the call", func() bool { it, _ := e.call(b, "c1"); return it.ID != "" })
	it, _ := e.call(b, "c1")
	if _, err := e.eng.StopWork(e.ctx, it.ID); !errors.Is(err, engine.ErrCannotStopWork) {
		t.Fatal(err)
	}
	if _, err := e.eng.StopWork(e.ctx, msg.ID); !errors.Is(err, engine.ErrCannotStopWork) {
		t.Fatal(err)
	}
	close(leave)
	e.waitFor("the turn", func() bool { return e.idle(b) })
	if it, d := e.call(b, "c1"); d.Stopped || it.Status != domain.ItemError {
		t.Fatalf("a stop that did not work leaves no mark: %+v", d)
	}
}

// A subagent asks like the bot, by the same rules; its call gets no item.
func TestSubagentPermission(t *testing.T) {
	var got runtime.PermissionDecision
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		got = r.Host().RequestPermission(ctx, runtime.PermissionRequest{Subagent: "Helper",
			ToolCall: runtime.ToolCall{ID: "s1", Title: "rm -rf x", Kind: "execute", Status: "pending", Input: json.RawMessage(`{"command":"rm -rf x"}`)},
			Options:  []runtime.PermissionOption{{ID: "yes", Kind: "allow_once"}, {ID: "no", Kind: "reject_once"}}})
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	b := e.bot("ana", domain.BotPermissions{Shell: false})
	_, _ = e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "go"})
	e.waitFor("the turn", func() bool { return e.idle(b) && len(e.items(b)) > 1 })
	if got.OptionID != "no" {
		t.Fatalf("a bot without the shell has no subagent with one: %+v", got)
	}
	if it, _ := e.call(b, "s1"); it.ID != "" {
		t.Fatal("the call of a subagent is no item")
	}
	time.Sleep(10 * time.Millisecond)
}
