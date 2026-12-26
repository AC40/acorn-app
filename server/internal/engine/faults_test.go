package engine_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

// A restart in the middle of a round: the member whose turn it was goes on,
// and those behind it still answer, each once.
func TestGroupRoundGoesOnAfterRestart(t *testing.T) {
	dir := t.TempDir()
	s := startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if r.Config().BotHandle == "ben" {
			<-ctx.Done()
			return runtime.TurnResult{}, ctx.Err()
		}
		r.Say("first " + r.Config().BotHandle)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}, nil, nil)
	g := s.group(s.bot("ana", domain.BotPermissions{}), s.bot("ben", domain.BotPermissions{}), s.bot("cleo", domain.BotPermissions{}))
	s.sendGroup(g, engine.MessageInput{Text: "@ana @ben @cleo what do you think?"})
	s.waitFor("ben works", func() bool {
		return len(answersBy(s.groupItems(g))) == 1 && slices.ContainsFunc(s.fake.Runtimes(), func(r *fakeruntime.Runtime) bool { return r.Config().BotHandle == "ben" && len(r.Prompts()) == 1 })
	})
	s.stop()
	s = startSrv(t, dir, func(_ context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Say("second " + r.Config().BotHandle)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}, nil, nil)
	defer s.stop()
	who := func() []string { a := answersBy(s.groupItems(g)); slices.Sort(a); return a }
	s.waitFor("all answers", func() bool { return len(who()) >= 3 && s.groupIdle(g) })
	time.Sleep(100 * time.Millisecond)
	if got := who(); !slices.Equal(got, []string{"ana", "ben", "cleo"}) {
		t.Fatalf("answers by %v", got)
	}
	if left, _ := s.store.SettingsWithPrefix(s.ctx, "group.round."); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// An ended card of a side chat comes back in the side chat, not in the chat.
func TestAskAgainInASideChat(t *testing.T) {
	tc := runtime.ToolCall{ID: "t1", Title: "Deploy", Kind: "delete", Input: json.RawMessage(`{"command":"deploy now"}`)}
	asked := false
	e := newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if !asked && strings.Contains(fakeruntime.PromptText(req), "deploy it") {
			asked = true
			r.Host().RequestPermission(ctx, runtime.PermissionRequest{ToolCall: tc,
				Options: []runtime.PermissionOption{{ID: "allow", Kind: "allow_once"}, {ID: "reject", Kind: "reject_once"}}})
		}
		r.Say("ok")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	e.appr.DefaultTimeout = 50 * time.Millisecond
	b := e.bot("lou", domain.BotPermissions{})
	side, _, err := e.eng.AskSide(e.ctx, b.ID, engine.MessageInput{Text: "deploy it"})
	if err != nil {
		t.Fatal(err)
	}
	var old []domain.ApprovalRequest
	e.waitFor("expired", func() bool {
		old, _ = e.store.ApprovalRequests(e.ctx, domain.ApprovalExpired, 10)
		return len(old) == 1 && old[0].ThreadID == side.ThreadID
	})
	if _, err := e.eng.AskAgain(e.ctx, old[0].ID); err != nil {
		t.Fatal(err)
	}
	users := func(thread string) int {
		items, _ := e.store.ItemsByKind(e.ctx, thread, []domain.ItemKind{domain.KindUserMessage}, 0, 10)
		return len(items)
	}
	if users(side.ThreadID) != 2 || users(b.ThreadID) != 0 {
		t.Fatalf("%d messages in the side chat, %d in the chat", users(side.ThreadID), users(b.ThreadID))
	}
	e.waitFor("idle", func() bool { return e.idle(b) })
}
