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
	"acorn/internal/store"
)

// A member leaves the group while its session still works on something else
// and the message of the group waits behind that: the round ends, and the
// others answer the next message.
func TestRoundEndsWhenAWaitingMemberIsRemoved(t *testing.T) {
	t.Parallel()
	s := newLateWork(t)
	s.sendGroup(s.group, engine.MessageInput{Text: "@ana and now?"})
	s.waitFor("the message waits for ana", func() bool { return domain.Deref(s.eng.GroupStatusOf(s.group.ID).BotID) == s.ana.ID })
	if _, err := s.groups.Update(s.ctx, s.group.ID, domain.GroupInput{MemberIDs: s.group.MemberIDs[1:]}); err != nil {
		t.Fatal(err)
	}
	s.sendGroup(s.group, engine.MessageInput{Text: "@ben are you there?"})
	s.waitFor("ben answers", func() bool {
		return strings.Join(answersBy(s.groupItems(s.group)), ",") == "ana,ben" && s.groupIdle(s.group)
	})
}

// Deleting bots whose routines have a second run waiting gives their places
// beside the chats back.
func TestRemovedBotsGiveTheirPlacesBesideTheChatBack(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(ctx context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		<-ctx.Done()
		return runtime.TurnResult{}, ctx.Err()
	}, &sink{})
	for _, name := range []string{"ana", "ben", "cy", "dan"} {
		b := e.bot(name, domain.BotPermissions{})
		r, _ := e.start(b, domain.RoutineOptions{Beside: true})
		if err := e.eng.EnqueueRoutine(e.ctx, r, domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, ScheduledFor: domain.Now()}); err != nil {
			t.Fatal(err)
		}
		e.waitFor("the first run works", func() bool { return len(e.status(b).Beside) == 1 })
		e.eng.BotRemoved(e.ctx, b.ID)
	}
	b := e.bot("eve", domain.BotPermissions{})
	e.start(b, domain.RoutineOptions{Beside: true})
	e.waitFor("a run of another bot starts", func() bool { return len(e.status(b).Beside) == 1 })
}

// lateWork is a group in which no round runs, while the session of ana works
// on an answer that came late. That work ends only when it is stopped.
type lateWork struct {
	*env
	group domain.Group
	ana   domain.Bot
}

func newLateWork(t *testing.T) lateWork {
	t.Helper()
	gaveUp, release := make(chan struct{}), make(chan struct{})
	var e *env
	e = newEnv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		switch text := fakeruntime.PromptText(req); {
		case r.Config().BotHandle != "ana", strings.Contains(text, "and now?"):
		case strings.Contains(text, "has now allowed it"):
			select {
			case <-r.CancelCh():
				return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
			case <-ctx.Done():
				return runtime.TurnResult{}, ctx.Err()
			}
		default:
			askAndGiveUp(ctx, e.store, r)
			close(gaveUp)
			<-release
		}
		r.Say("ok")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	})
	s := lateWork{env: e, ana: e.bot("ana", domain.BotPermissions{})}
	s.group = e.group(s.ana, e.bot("ben", domain.BotPermissions{}), e.bot("cy", domain.BotPermissions{}))
	e.sendGroup(s.group, engine.MessageInput{Text: "@ana deploy"})
	<-gaveUp
	e.allowTheCard()
	close(release)
	e.waitFor("ana reads the late answer", func() bool {
		return len(answersBy(e.groupItems(s.group))) == 1 && len(e.promptTexts()) == 2 && e.groupIdle(s.group)
	})
	return s
}

// askAndGiveUp asks for permission and gives up on the call as soon as the
// card is there, as an agent does that a call takes too long for.
func askAndGiveUp(ctx context.Context, st *store.Store, r *fakeruntime.Runtime) {
	call, giveUp := context.WithCancel(ctx)
	defer giveUp()
	go func() {
		for call.Err() == nil {
			if ps, _ := st.ApprovalRequests(call, domain.ApprovalPending, 10); len(ps) > 0 {
				giveUp()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	r.Host().RequestPermission(call, runtime.PermissionRequest{
		ToolCall: runtime.ToolCall{ID: "t1", Title: "Deploy", Kind: "delete", Input: json.RawMessage(`{"command":"deploy now"}`)},
		Options:  []runtime.PermissionOption{{ID: "allow", Kind: "allow_once"}, {ID: "reject", Kind: "reject_once"}}})
}

// allowTheCard answers the only open card.
func (e *env) allowTheCard() {
	e.t.Helper()
	ps, err := e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
	if err != nil || len(ps) != 1 {
		e.t.Fatalf("%d open cards, %v", len(ps), err)
	}
	if _, err := e.appr.Decide(e.ctx, ps[0].ID, domain.DecisionAllowOnce, "", "test"); err != nil {
		e.t.Fatal(err)
	}
}
