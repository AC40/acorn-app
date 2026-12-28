package chief

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/notify"
	"acorn/internal/outside"
	"acorn/internal/store"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

type Routines interface {
	List(ctx context.Context, botID string) ([]domain.Routine, error)
	Create(ctx context.Context, in domain.RoutineInput, createdBy domain.RoutineMaker) (domain.Routine, error)
	Update(ctx context.Context, id string, p domain.RoutinePatch) (domain.Routine, error)
	Delete(ctx context.Context, id string) error
}

type Mail interface {
	ForBot(ctx context.Context, botID string) ([]domain.MailAccount, error)
	SentFolder(ctx context.Context, accountID string) (string, error)
	Since(ctx context.Context, botID string, since time.Time, limit int) ([]domain.Letter, error)
}

type Writer interface {
	Create(ctx context.Context, it *domain.Item) error
}

type Engine interface {
	TurnOf(ctx context.Context, call tools.Call) string
	TellLater(ctx context.Context, botID, text string)
}

type Deps struct {
	Store               *store.Store
	Routines            Routines
	Mail                Mail
	Notify              *notify.Service
	Writer              Writer
	Bus                 events.Publisher
	Engine              Engine
	Log                 *slog.Logger
	Calendar            func(ctx context.Context, botID string) bool
	Reading             func(ctx context.Context, botID, turnID string) (from []domain.OutsideMark, userTurn bool)
	Marker              outside.Marker
	MarkKept            func(ctx context.Context, botID, turnID, label string)
	Partner             func(ctx context.Context, from, who string) bool
	Wrote               func(ctx context.Context, address string) bool
	FamiliarEnoughToAsk func(ctx context.Context, address, who string, now time.Time) bool
	MailDoes            func(ctx context.Context, call tools.Call, turnID string, c Change, mail domain.Letter) bool
	UserMeans           func(ctx context.Context, call tools.Call, turnID string, c Change, from []domain.OutsideMark) bool
	StillForgotten      func(ctx context.Context, botID, text string) (string, error)
	Now                 func() time.Time
}

type Service struct {
	Deps

	passes sync.Map
	syncMu sync.Mutex
	tellMu sync.Mutex
	wake   chan struct{}

	briefMu sync.Mutex
	briefs  map[string]time.Time
}

func New(d Deps) *Service {
	deps.Check("chief", d, "Log", "Now")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Now == nil {
		d.Now = domain.Now
	}
	return &Service{Deps: d, wake: make(chan struct{}, 1), briefs: map[string]time.Time{}}
}

const (
	DefaultBrief  = "07:00"
	DefaultBudget = 3
	DefaultFrom   = "22:00"
	DefaultTo     = "07:00"
	maxBudget     = 10
)

type invalid string

func (e invalid) Error() string { return string(e) }

func (s *Service) Settings(ctx context.Context, botID string) (domain.ChiefSettings, error) {
	c, ok, err := s.Store.Chief(ctx, botID)
	if !ok {
		c = domain.ChiefSettings{BotID: botID, WorkList: true, BriefAt: DefaultBrief, Budget: DefaultBudget, QuietFrom: DefaultFrom, QuietTo: DefaultTo}
	}
	return c, err
}

func (s *Service) WorkListOn(ctx context.Context, botID string) bool {
	c, err := s.Settings(ctx, botID)
	return err == nil && c.On && c.WorkList
}

type Patch struct {
	On        *bool   `json:"on"`
	WorkList  *bool   `json:"workList"`
	BriefAt   *string `json:"briefAt"`
	Budget    *int    `json:"budget"`
	QuietFrom *string `json:"quietFrom"`
	QuietTo   *string `json:"quietTo"`
}

func (s *Service) Set(ctx context.Context, botID string, p Patch) (domain.ChiefSettings, error) {
	c, err := s.Settings(ctx, botID)
	if err != nil {
		return c, err
	}
	for _, f := range []struct {
		to   *string
		from *string
	}{{&c.BriefAt, p.BriefAt}, {&c.QuietFrom, p.QuietFrom}, {&c.QuietTo, p.QuietTo}} {
		if f.from == nil {
			continue
		}
		t, err := time.Parse("15:04", strings.TrimSpace(*f.from))
		if err != nil {
			return c, invalid("a time looks like 07:00")
		}
		*f.to = t.Format("15:04")
	}
	if p.Budget != nil {
		if *p.Budget < 0 || *p.Budget > maxBudget {
			return c, invalid(fmt.Sprintf("the budget is 0 to %d interruptions a day", maxBudget))
		}
		c.Budget = *p.Budget
	}
	if p.On != nil {
		c.On = *p.On
	}
	if p.WorkList != nil {
		c.WorkList = *p.WorkList
	}
	if err := s.Store.PutChief(ctx, c); err != nil {
		return c, err
	}
	s.changed(botID)
	return c, s.Sync(ctx, botID)
}

func (s *Service) changed(botID string) {
	s.Bus.Publish(events.TypeChiefUpdated, map[string]string{"botId": botID})
}

func (s *Service) loc(ctx context.Context) *time.Location { return usertz.Location(ctx, s.Store) }

func at(t time.Time, clock string) time.Time {
	c, err := time.Parse("15:04", clock)
	if err != nil {
		c = time.Date(0, 1, 1, 7, 0, 0, 0, time.UTC)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), c.Hour(), c.Minute(), 0, 0, t.Location())
}

func nextBrief(c domain.ChiefSettings, t time.Time) time.Time {
	if b := at(t, c.BriefAt); b.After(t) {
		return b
	}
	return at(t.AddDate(0, 0, 1), c.BriefAt)
}

func lastBrief(c domain.ChiefSettings, t time.Time) time.Time {
	return nextBrief(c, t).AddDate(0, 0, -1)
}

func quiet(c domain.ChiefSettings, t time.Time) (bool, time.Time) {
	if c.QuietFrom == c.QuietTo {
		return false, t
	}
	from, to := at(t, c.QuietFrom), at(t, c.QuietTo)
	if from.Before(to) {
		return !t.Before(from) && t.Before(to), to
	}
	if t.Before(to) {
		return true, to
	}
	return !t.Before(from), at(t.AddDate(0, 0, 1), c.QuietTo)
}
