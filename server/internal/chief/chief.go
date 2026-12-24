// Package chief makes a bot the user's chief of staff: it keeps a list of
// open work, writes one brief a day, and interrupts rarely and for a reason.
//
// The bot decides what matters. The server decides how often it may speak:
// the budget, the quiet hours, "once for one thing" and "the brief is early
// enough" are rules here (tell.go) and not requests to a model.
//
// The work is done by routines that Acorn keeps itself (sync.go). They run
// beside the chat, with few tools: none that sends, deletes, runs a program
// or opens a page, so a mail that gives orders has nothing to give them to.
package chief

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/notify"
	"acorn/internal/store"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

// Routines is what the chief needs of the routines (package routines).
type Routines interface {
	List(ctx context.Context, botID string) ([]domain.Routine, error)
	Create(ctx context.Context, in domain.RoutineInput, createdBy string) (domain.Routine, error)
	Update(ctx context.Context, id string, p domain.RoutinePatch) (domain.Routine, error)
	Delete(ctx context.Context, id string) error
}

// Mail is what it needs of the user's mail (package mailaccounts).
type Mail interface {
	ForBot(ctx context.Context, botID string) ([]domain.MailAccount, error)
	SentFolder(ctx context.Context, accountID string) (string, error)
	Since(ctx context.Context, botID string, since time.Time, limit int) []domain.Letter
}

// Writer puts messages into the bot's thread (package threads).
type Writer interface {
	Create(ctx context.Context, it *domain.Item) error
}

// Service runs the chiefs of staff.
type Service struct {
	Store    *store.Store
	Routines Routines
	Mail     Mail
	Notify   *notify.Service
	Writer   Writer
	Bus      events.Publisher
	Log      *slog.Logger
	// Calendar says whether the bot may read the user's calendar.
	Calendar func(ctx context.Context, botID string) bool
	// Reading says what a session has read from others (package approvals).
	Reading func(ctx context.Context, botID, turnID string) (from []string, userTurn bool)
	// MarkKept marks a turn that is given what the bot wrote earlier.
	MarkKept func(ctx context.Context, botID, turnID, label string)
	// Partner says whether an address belongs to a person who is known only by
	// name (package senders).
	Partner func(ctx context.Context, from, who string) bool
	// Wrote says whether the user has written to an address, and Familiar
	// whether it has been writing for some time as this person.
	Wrote    func(ctx context.Context, address string) bool
	Familiar func(ctx context.Context, address, who string, now time.Time) bool
	// MailDoes says whether a mail that the user wrote is the reason for a
	// change of work, as mayChange writes it.
	MailDoes func(ctx context.Context, call tools.Call, turnID, change string, mail domain.Letter) bool
	// UserMeans says whether the user asked for a change, in a chat that has
	// also read text of others.
	UserMeans func(ctx context.Context, call tools.Call, turnID, tool, text string, from []string) bool
	// StillForgotten takes out of a text what the user told the bot to forget.
	StillForgotten func(ctx context.Context, botID, text string) (string, error)
	// TurnOf names the turn of a call.
	TurnOf func(ctx context.Context, call tools.Call) string
	// TellLater tells the bot's chat session something with the next message.
	TellLater func(ctx context.Context, botID, text string)
	Now       func() time.Time

	syncMu sync.Mutex
	tellMu sync.Mutex
	chatMu sync.Mutex
	byChat map[string]time.Time // work the chat changed itself (chatnews.go)
	wake   chan struct{}
}

// New completes a service with its defaults.
func New(c *Service) *Service {
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.Now == nil {
		c.Now = domain.Now
	}
	c.wake = make(chan struct{}, 1)
	return c
}

// Defaults of a chief of staff.
const (
	DefaultBrief  = "07:00"
	DefaultBudget = 3
	DefaultFrom   = "22:00"
	DefaultTo     = "07:00"
	maxBudget     = 10
)

// ErrInvalid is returned for settings that make no sense.
var ErrInvalid = errors.New("invalid")

// Settings returns the settings of a bot, with the defaults when it never
// had any.
func (s *Service) Settings(ctx context.Context, botID string) (domain.ChiefSettings, error) {
	c, ok, err := s.Store.Chief(ctx, botID)
	if !ok {
		c = domain.ChiefSettings{BotID: botID, WorkList: true, BriefAt: DefaultBrief, Budget: DefaultBudget, QuietFrom: DefaultFrom, QuietTo: DefaultTo}
	}
	return c, err
}

// On reports whether a bot is a chief of staff.
func (s *Service) On(ctx context.Context, botID string) bool {
	c, ok, err := s.Store.Chief(ctx, botID)
	return err == nil && ok && c.On
}

// WorkListOn reports whether a bot is a chief of staff with the open work list on.
func (s *Service) WorkListOn(ctx context.Context, botID string) bool {
	c, ok, err := s.Store.Chief(ctx, botID)
	return err == nil && ok && c.On && c.WorkList
}

// Patch changes some settings.
type Patch struct {
	On        *bool   `json:"on"`
	WorkList  *bool   `json:"workList"`
	BriefAt   *string `json:"briefAt"`
	Budget    *int    `json:"budget"`
	QuietFrom *string `json:"quietFrom"`
	QuietTo   *string `json:"quietTo"`
}

// Set changes the settings and brings the routines in line.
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
			return c, fmt.Errorf("%w: a time looks like 07:00", ErrInvalid)
		}
		*f.to = t.Format("15:04")
	}
	if p.Budget != nil {
		if *p.Budget < 0 || *p.Budget > maxBudget {
			return c, fmt.Errorf("%w: the budget is 0 to %d interruptions a day", ErrInvalid, maxBudget)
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
	if s.Bus != nil {
		s.Bus.Publish(events.TypeChiefUpdated, map[string]string{"botId": botID})
	}
}

func (s *Service) loc(ctx context.Context) *time.Location { return usertz.Location(ctx, s.Store) }

// at is a time of day on the day of t.
func at(t time.Time, clock string) time.Time {
	c, err := time.Parse("15:04", clock)
	if err != nil {
		c = time.Date(0, 1, 1, 7, 0, 0, 0, time.UTC)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), c.Hour(), c.Minute(), 0, 0, t.Location())
}

// nextBrief is the first brief after t.
func nextBrief(c domain.ChiefSettings, t time.Time) time.Time {
	if b := at(t, c.BriefAt); b.After(t) {
		return b
	}
	return at(t.AddDate(0, 0, 1), c.BriefAt)
}

// lastBrief is the brief before t.
func lastBrief(c domain.ChiefSettings, t time.Time) time.Time {
	return nextBrief(c, t).AddDate(0, 0, -1)
}

// quiet reports whether t is in the quiet hours, and when they end.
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
