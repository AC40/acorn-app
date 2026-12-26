package engine

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine/enginetest"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/runtime"
	"acorn/internal/skills"
)

// safetyEnv is an engine with one bot, to ask what the safety check would see.
type safetyEnv struct {
	*Engine
	*approvalstest.Env
}

func newSafetyEnv(t testing.TB) *safetyEnv {
	t.Helper()
	ref := new(Ref)
	e := approvalstest.NewEnv(t, ref)
	return &safetyEnv{Env: e, Engine: New(ref, Deps{Store: e.Store, Bus: e.Bus, Writer: e.Writer, Files: e.Files, Memory: memory.New(e.Store, e.Writer), Approvals: e.Approvals,
		Tokens: auth.NewBotTokens([]byte("k"), e.Store), Skills: skills.New(filepath.Join(e.Dir, "skills"), e.Bus, http.DefaultClient), Notify: notify.New(e.Store, e.Bus),
		Routines: struct{ RoutineSink }{}, Usage: struct{ UsageRecorder }{},
		Sites: enginetest.OpenSites{}, Spending: enginetest.NoLimits{}, LimitNote: enginetest.NoNote}, Config{})}
}

// seen is what the check asks about an address in the thread of the bot.
func (e *safetyEnv) seen(ctx context.Context) func(string) bool {
	var info approvals.TurnInfo
	e.evidence.Thread(ctx, &info, e.Bot.ThreadID)
	return info.Seen
}

// checkedTurn is a turn of the bot that has read a mail, and a check that answers
// "allow" after it has called during.
func checkedTurn(t *testing.T, e *safetyEnv, during func(prompt string)) *turnHost {
	t.Helper()
	e.ReadsMail(e.Bot)
	e.Bot.Permissions.Shell, e.Bot.Permissions.Network = true, true
	if err := e.Store.UpdateBot(t.Context(), e.Bot.ID, func(b *domain.Bot) error { b.Permissions = e.Bot.Permissions; return nil }); err != nil {
		t.Fatal(err)
	}
	approvalstest.Turn(e.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(e.Bot.ID), UserSaid: []string{"Run x.sh"}, Seen: e.seen(context.Background())}
	})
	approvalstest.Ask(e.Approvals, func(_ context.Context, _, prompt string) (string, string, error) {
		during(prompt)
		return `{"decision":"allow","reason":"It is what the user asked for."}`, "test", nil
	})
	a := newActor(e.Engine, domain.ChatSession(e.Bot.ID), t.Context())
	return &turnHost{a: a, bot: e.Bot, turnID: "T", ctx: t.Context(), tools: map[string]*toolCall{}}
}

var yesOrNo = []runtime.PermissionOption{{ID: "yes", Kind: "allow_once"}, {ID: "no", Kind: "reject_once"}}

// asksTheUser reports whether a command of the turn waits for the user. With
// no card the check has decided, and the command may run or not.
func (h *turnHost) asksTheUser(t *testing.T, line string) (card, allowed bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan runtime.PermissionDecision, 1)
	go func() { done <- h.permit(ctx, approvalstest.ExecCall(line), yesOrNo, false) }()
	for {
		select {
		case d := <-done:
			return false, d.OptionID == "yes"
		case <-time.After(5 * time.Millisecond):
		}
		l, err := h.a.e.Store.ApprovalRequests(t.Context(), domain.ApprovalPending, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(l) > 0 {
			cancel()
			<-done
			return true, false
		}
	}
}
