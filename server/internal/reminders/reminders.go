package reminders

import (
	"context"
	"log/slog"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

var After = []time.Duration{15 * time.Minute, 4 * time.Hour}

const (
	together        = 5 * time.Minute
	tooLateToAnswer = time.Minute
	lookEvery       = 20 * time.Second
	maxWaiting      = 1000
)

type Apps interface {
	AppThatShowsReminders(ctx context.Context) (deviceID string, inUse bool)
}

type Phone interface {
	TakesRequests(ctx context.Context) bool
	ToldLate(requestID string) (at time.Time, stillKept bool)
	Remind(ctx context.Context, requests []domain.ApprovalRequest)
}

type Deps struct {
	Store *store.Store
	Bus   events.Publisher
	Log   *slog.Logger
	Apps  Apps
	Phone Phone
	Muted func(ctx context.Context, chatID string) bool
	After []time.Duration
}

type Service struct {
	Deps
	given map[string]int
}

type Reminder struct {
	DeviceID string                   `json:"deviceId"`
	Requests []domain.ApprovalRequest `json:"requests"`
}

func New(d Deps) *Service {
	deps.Check("reminders", d, "Log", "After")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.After == nil {
		d.After = After
	}
	return &Service{Deps: d, given: map[string]int{}}
}

func (s *Service) Run(ctx context.Context) {
	look := time.NewTicker(s.lookEvery())
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
			s.remind(ctx, time.Now())
		}
	}
}

func (s *Service) lookEvery() time.Duration { return min(lookEvery, s.After[0]/10) }

func (s *Service) together() time.Duration { return min(together, s.After[0]/3) }

func (s *Service) remind(ctx context.Context, now time.Time) {
	waiting, err := s.Store.ApprovalRequests(ctx, domain.ApprovalPending, maxWaiting)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Error("reminders: read what waits", "err", err)
		}
		return
	}
	s.forgetAllBut(waiting)
	device, inUse := s.Apps.AppThatShowsReminders(ctx)
	var soon []domain.ApprovalRequest
	anyDue := false
	for _, r := range waiting {
		told, firstAlertKept := s.Phone.ToldLate(r.ID)
		if firstAlertKept && !inUse {
			continue
		}
		due, more := s.due(r, told)
		if more && !due.After(now.Add(s.together())) {
			soon = append(soon, r)
			anyDue = anyDue || !due.After(now)
		}
	}
	if !anyDue {
		return
	}
	var tell []domain.ApprovalRequest
	for _, r := range soon {
		s.given[r.ID] = max(s.given[r.ID]+1, s.passed(r, now))
		if !s.Muted(ctx, s.chatOf(ctx, r)) && (r.ExpiresAt == nil || r.ExpiresAt.Sub(now) >= tooLateToAnswer) {
			tell = append(tell, r)
		}
	}
	switch {
	case len(tell) == 0:
	case !inUse && s.Phone.TakesRequests(ctx):
		s.Phone.Remind(ctx, tell)
	case device != "":
		s.Bus.Publish(events.TypeApprovalReminder, Reminder{DeviceID: device, Requests: tell})
	}
}

func (s *Service) due(r domain.ApprovalRequest, toldLate time.Time) (at time.Time, more bool) {
	n := s.given[r.ID]
	if n >= len(s.After) {
		return at, false
	}
	at = r.CreatedAt.Add(s.After[n])
	if late := toldLate.Add(s.After[0]); !toldLate.IsZero() && late.After(at) {
		at = late
	}
	return at, true
}

func (s *Service) passed(r domain.ApprovalRequest, now time.Time) (n int) {
	for _, after := range s.After {
		if !r.CreatedAt.Add(after).After(now) {
			n++
		}
	}
	return n
}

func (s *Service) forgetAllBut(waiting []domain.ApprovalRequest) {
	still := make(map[string]int, len(s.given))
	for _, r := range waiting {
		if n := s.given[r.ID]; n > 0 {
			still[r.ID] = n
		}
	}
	s.given = still
}

func (s *Service) chatOf(ctx context.Context, r domain.ApprovalRequest) string {
	if g, err := s.Store.GroupByThread(ctx, r.ThreadID); err == nil {
		return g.ID
	}
	return r.BotID
}
