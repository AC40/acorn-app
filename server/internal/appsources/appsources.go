package appsources

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/store"
)

type Calendars interface {
	Appointments(ctx context.Context, botID string, until time.Time) ([]appevents.PlaceDates, error)
	MayReadCalendar(ctx context.Context, botID string) bool
}

type Mail interface {
	NewMail(ctx context.Context, account, folder string, cur mailbox.Cursor) ([]appevents.Mail, mailbox.Cursor, error)
	RecentMail(ctx context.Context, account, folder string, n int) ([]appevents.Mail, error)
	MailFolders(ctx context.Context, account string) ([]string, error)
}

type Service struct {
	Store     *store.Store
	Mail      Mail
	Calendars Calendars
	Now       func() time.Time
}

func New(st *store.Store, cal Calendars, mail Mail) *Service {
	return &Service{Store: st, Calendars: cal, Mail: mail, Now: func() time.Time { return time.Now().UTC() }}
}

type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return InvalidError{fmt.Sprintf(format, a...)} }

type app interface {
	check(c domain.EventConfig, keep *domain.EventConfig) error
	read(ctx context.Context, botID string, c domain.EventConfig, old *memory, now time.Time) (take takeFunc, next time.Duration, err error)
	sample(ctx context.Context, botID string, c domain.EventConfig, now time.Time) (list []appevents.Event, span string, err error)
}

type takeFunc func(m *memory, now time.Time) []appevents.Event

func (s *Service) app(source string) (app, error) {
	switch source {
	case appevents.Email:
		return email{s}, nil
	case appevents.Calendar:
		return calendar{s}, nil
	}
	return nil, invalid("unknown app %q", source)
}

func (s *Service) Normalize(ctx context.Context, c *domain.EventConfig) error {
	c.Source = strings.TrimSpace(c.Source)
	if err := appevents.Check(c.Source, c.Events, c.Filters); err != nil {
		return InvalidError{err.Error()}
	}
	src, err := s.app(c.Source)
	if err != nil {
		return err
	}
	c.Events = slices.Compact(slices.Sorted(slices.Values(c.Events)))
	keep := domain.EventConfig{Source: c.Source, Events: c.Events, Filters: c.Filters, AccountID: strings.TrimSpace(c.AccountID)}
	if err := src.check(*c, &keep); err != nil {
		return err
	}
	if keep.AccountID != "" {
		a, err := s.Store.EventAccount(ctx, keep.AccountID)
		if errors.Is(err, store.ErrNotFound) || err == nil && a.Source != c.Source {
			return invalid("the account of this trigger is not there any more; pick another one")
		}
		if err != nil {
			return err
		}
	}
	*c = keep
	return nil
}

func SameSource(a, b *domain.EventConfig) bool {
	key := func(c *domain.EventConfig) string {
		if c == nil {
			return ""
		}
		k := *c
		k.Filters = nil
		raw, _ := json.Marshal(k)
		return string(raw)
	}
	return key(a) == key(b)
}

func SameFilters(a, b *domain.EventConfig) bool {
	x, _ := json.Marshal(a.Filters)
	y, _ := json.Marshal(b.Filters)
	return string(x) == string(y)
}

type memory struct {
	Lists    map[string]*appevents.Memory `json:"lists,omitempty"`
	Mail     mailbox.Cursor               `json:"mail,omitzero"`
	Checked  time.Time                    `json:"checked,omitzero"`
	Calendar appevents.CalendarMemory     `json:"calendar,omitzero"`
}

func (m *memory) list(name string) *appevents.Memory {
	if m.Lists == nil {
		m.Lists = map[string]*appevents.Memory{}
	}
	if m.Lists[name] == nil {
		m.Lists[name] = &appevents.Memory{}
	}
	return m.Lists[name]
}

func load(raw json.RawMessage) *memory {
	m := &memory{}
	_ = json.Unmarshal(raw, m)
	return m
}

type Reading struct {
	Take func(mem json.RawMessage, now time.Time) ([]appevents.Event, json.RawMessage)
	Next time.Duration
}

func Every(c domain.EventConfig) time.Duration {
	if c.Source == appevents.Calendar {
		return 5 * time.Minute
	}
	return 2 * time.Minute
}

func matching(list []appevents.Event, c domain.EventConfig) []appevents.Event {
	return slices.DeleteFunc(list, func(e appevents.Event) bool { return !e.Matches(c.Events, c.Filters) })
}

func (s *Service) Read(ctx context.Context, botID string, c domain.EventConfig, mem json.RawMessage) (Reading, error) {
	src, err := s.app(c.Source)
	if err != nil {
		return Reading{}, err
	}
	take, next, err := src.read(ctx, botID, c, load(mem), s.Now())
	if err != nil {
		return Reading{}, err
	}
	return Reading{Next: cmp.Or(next, Every(c)), Take: func(raw json.RawMessage, now time.Time) ([]appevents.Event, json.RawMessage) {
		m := load(raw)
		out := matching(take(m, now), c)
		m.Checked = now
		raw, _ = json.Marshal(m)
		return out, raw
	}}, nil
}

type Sample struct {
	Events []appevents.Event `json:"events"`
	Seen   int               `json:"seen"`
	Span   string            `json:"span"`
}

func newestFirst(list []appevents.Event) []appevents.Event {
	slices.SortStableFunc(list, func(a, b appevents.Event) int { return a.At.Compare(b.At) })
	slices.Reverse(list)
	return list
}

func (s *Service) Sample(ctx context.Context, botID string, c domain.EventConfig) (Sample, error) {
	out := Sample{Events: []appevents.Event{}}
	if err := s.Normalize(ctx, &c); err != nil {
		return out, err
	}
	src, err := s.app(c.Source)
	if err != nil {
		return out, err
	}
	list, span, err := src.sample(ctx, botID, c, s.Now())
	if err != nil {
		return out, err
	}
	out.Span = span
	for _, e := range list {
		if !e.Matches(c.Events, nil) {
			continue
		}
		out.Seen++
		if len(out.Events) < 8 && e.Matches(nil, c.Filters) {
			e.Text = domain.Truncate(strings.Join(strings.Fields(e.Text), " "), 200)
			out.Events = append(out.Events, e)
		}
	}
	return out, nil
}
