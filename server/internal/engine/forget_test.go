package engine_test

import (
	"errors"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/store"
)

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

func TestForgetWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	e := newEnv(t, fakeruntime.Gate(release))
	e.fake.OpenDelay = 200 * time.Millisecond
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

func TestForgetIsDoneWhenASessionStopsBeforeItsTurnEnds(t *testing.T) {
	t.Parallel()
	e := newEnv(t, fakeruntime.Gate(nil))
	b := e.bot("ada", domain.BotPermissions{})
	e.say(b, "one")
	e.waitFor("the turn", func() bool { return len(e.promptTexts()) == 1 })
	done := make(chan struct{})
	e.eng.EndSessions(e.ctx, b.ID, func() { close(done) })
	e.eng.BotRemoved(e.ctx, b.ID)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("it still waits for a session that is gone")
	}
}
