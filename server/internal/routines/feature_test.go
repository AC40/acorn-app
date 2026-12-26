package routines

import (
	"context"
	"errors"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/features"
)

func TestRoutinesTurnedOffRestAndComeBackWithoutLateRuns(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	mine := f.with(t, domain.RoutineOptions{})
	chiefs, err := f.svc.Create(ctx, domain.RoutineInput{BotID: f.bot.ID, Name: "Brief", Prompt: "x",
		Triggers: []domain.Trigger{hourly()}, Enabled: true}, domain.CreatedByChief)
	f.must(t, err)
	f.feature(t, false)
	f.advance(3 * time.Hour)
	f.svc.tick(ctx)
	if f.enq.count() != 1 || f.enq.last().RoutineID != chiefs.ID {
		t.Fatalf("only the routine of the chief runs: %+v", f.enq.runs)
	}
	var off *features.OffError
	if _, err := f.svc.RunNow(ctx, mine.ID); !errors.As(err, &off) {
		t.Fatalf("run now: %v", err)
	}
	f.feature(t, true)
	f.svc.tick(ctx)
	if f.enq.count() != 1 {
		t.Fatalf("a late run: %+v", f.enq.last())
	}
	r := f.get(t, mine.ID)
	if !r.Enabled || r.NextRunAt == nil || !r.NextRunAt.After(f.svc.now()) || r.MissedRuns != nil {
		t.Fatalf("%+v", r)
	}
	f.advance(61 * time.Minute)
	f.svc.tick(ctx)
	if f.enq.count() != 3 {
		t.Fatalf("both run again: %d", f.enq.count())
	}
}
