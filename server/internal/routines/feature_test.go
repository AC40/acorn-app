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
	f.feature(t, false)
	f.advance(3 * time.Hour)
	f.svc.tick(ctx)
	if f.enq.count() != 0 {
		t.Fatalf("a routine ran while routines are off: %+v", f.enq.runs)
	}
	var off *features.OffError
	if _, err := f.svc.RunNow(ctx, mine.ID); !errors.As(err, &off) {
		t.Fatalf("run now: %v", err)
	}
	f.feature(t, true)
	f.svc.tick(ctx)
	if f.enq.count() != 0 {
		t.Fatalf("a late run: %+v", f.enq.last())
	}
	r := f.get(t, mine.ID)
	if !r.Enabled || r.NextRunAt == nil || !r.NextRunAt.After(f.svc.now()) || r.MissedRuns != nil {
		t.Fatalf("%+v", r)
	}
	f.advance(61 * time.Minute)
	f.svc.tick(ctx)
	if f.enq.count() != 1 {
		t.Fatalf("it runs again: %d", f.enq.count())
	}
}
