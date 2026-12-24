package engine_test

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"context"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/memory"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

// Work that was to go on by itself rests after the server went back to a
// backup; its card can still be used.
func TestPlannedWorkRestsAfterABackup(t *testing.T) {
	dir := t.TempDir()
	back := time.Now().Add(4 * time.Second) // enough time to plan it, on a slow machine too
	script, _ := mailThenFail(quotaError(back))
	s := startSrv(t, dir, script, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "work")
	s.waitFor("error", func() bool { return count(s.items(b), domain.KindError) == 1 })
	if _, err := s.eng.SetAutoResume(s.ctx, s.last(b, domain.KindError).ID, true); err != nil {
		t.Fatal(err)
	}
	s.stop()

	st, err := store.Open(context.Background(), filepath.Join(dir, "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.AfterBackup(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	st.Close()

	var n atomic.Int32
	s = startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		n.Add(1)
		return fakeruntime.Echo(ctx, r, req)
	}, nil, nil)
	defer s.stop()
	time.Sleep(time.Until(back) + 500*time.Millisecond)
	if n.Load() != 0 {
		t.Fatal("old work went on after the restore")
	}
	if r := recovery(t, s.last(b, domain.KindError)); r.State != domain.RecoveryOpen || r.ResumeAt != nil {
		t.Fatalf("card: %+v", r)
	}
}

// A core memory the user adds reaches a bot whose session is open.
func TestUserMemoryReachesTheOpenSession(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.Resume = true
	b := e.bot("ada", domain.BotPermissions{})
	turn := func(n int) {
		t.Helper()
		if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "hi"}); err != nil {
			t.Fatal(err)
		}
		e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == n })
	}
	turn(1)
	ms := memory.New(e.store)
	m, err := ms.Save(e.ctx, b.ID, domain.MemoryCore, "The user likes tea.", "user")
	if err != nil {
		t.Fatal(err)
	}
	ms.UserChanged(e.ctx, domain.Memory{}, m)
	turn(2)
	if n := len(e.fake.Runtimes()); n != 2 {
		t.Fatalf("%d sessions", n)
	}
	if !strings.Contains(e.fake.Last().Config().SystemPrompt, "likes tea") {
		t.Fatal("the bot does not know it")
	}
}
