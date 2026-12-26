package engine_test

import (
	"errors"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/store"
)

// A session that nobody has opened since the server started would bring the
// forgotten words back, so every stored one ends: the chat's, that of a
// group on a fallback and that of a task with its own brain.
func TestForgetEndsStoredSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b, other := e.bot("ada", domain.BotPermissions{}), e.bot("bob", domain.BotPermissions{})
	put := func(b domain.Bot, harness string) {
		if err := e.store.PutRuntimeSession(e.ctx, domain.RuntimeSession{BotID: b.ID, Harness: harness, SessionID: "old", UpdatedAt: domain.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	own, fallback := domain.HarnessKey(b.Brain), domain.HarnessKey(otherBrain)
	stored := []string{own, own + "@g1", fallback + "@g1", fallback + "#t1"}
	for _, h := range stored {
		put(b, h)
	}
	put(other, own)
	done := make(chan struct{})
	e.eng.EndSessions(e.ctx, b.ID, func() { close(done) })
	<-done
	for _, h := range stored {
		if _, err := e.store.RuntimeSession(e.ctx, b.ID, h); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("session %q: %v", h, err)
		}
	}
	if _, err := e.store.RuntimeSession(e.ctx, other.ID, own); err != nil {
		t.Errorf("the session of another bot: %v", err)
	}
}

// The words may be cleaned from the agent's files only when no turn uses
// them, and what the running turn stored must not be opened again.
func TestForgetWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	e := newEnv(t, fakeruntime.Gate(release))
	e.fake.OpenDelay = 200 * time.Millisecond // the session is stored after the forgetting began
	b := e.bot("ada", domain.BotPermissions{})
	e.say(b, "one")
	e.waitFor("the turn", func() bool { return e.eng.CurrentTurn(domain.ChatSession(b.ID)) != "" })
	done := make(chan struct{})
	e.eng.EndSessions(e.ctx, b.ID, func() { close(done) })
	select {
	case <-done:
		t.Fatal("ended while the turn worked")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-done
	e.say(b, "two")
	e.waitFor("the next turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == 2 })
	if rs := e.fake.Runtimes(); len(rs) != 2 || !rs[0].Closed() || rs[1].Config().ResumeID != "" {
		t.Fatalf("%d sessions; the last resumes %q", len(rs), e.fake.Last().Config().ResumeID)
	}
}
