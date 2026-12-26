package engine_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

// Work that was to go on by itself rests after the server went back to a
// backup; its card can still be used.
func TestPlannedWorkRestsAfterABackup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script, _ := mailThenFail(quotaError(time.Now().Add(time.Hour)))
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
	}, hoursLater(2), nil)
	defer s.stop()
	time.Sleep(100 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatal("old work went on after the restore")
	}
	if r := recovery(t, s.last(b, domain.KindError)); r.State != domain.RecoveryOpen || r.ResumeAt != nil {
		t.Fatalf("card: %+v", r)
	}
}
