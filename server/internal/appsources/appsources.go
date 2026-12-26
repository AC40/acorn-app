// Package appsources connects the events of apps (package appevents) with
// the user's sign-ins: it keeps the accounts, reads what is new for a
// trigger, shows samples in the editor and takes the webhooks of the apps.
package appsources

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/store"
)

// Calendars reads the user's calendars (package apple).
type Calendars interface {
	// Appointments gives the dates of each place that answered.
	Appointments(ctx context.Context, botID string, until time.Time) ([]appevents.PlaceDates, error)
	// MayReadCalendar reports whether the user gave a bot the calendar.
	MayReadCalendar(ctx context.Context, botID string) bool
}

// Mail reads the user's mail accounts (package mailaccounts).
type Mail interface {
	NewMail(ctx context.Context, account, folder string, cur mailbox.Cursor) ([]appevents.Mail, mailbox.Cursor, error)
	RecentMail(ctx context.Context, account, folder string, n int) ([]appevents.Mail, error)
	MailFolders(ctx context.Context, account string) ([]string, error)
	Delete(ctx context.Context, account string) error
}

// Service reads event sources.
type Service struct {
	Store     *store.Store
	Mail      Mail
	Calendars Calendars
	Client    *appevents.Client
	Now       func() time.Time
}

// New returns a service.
func New(st *store.Store, cal Calendars, mail Mail) *Service {
	return &Service{Store: st, Calendars: cal, Mail: mail, Now: func() time.Time { return time.Now().UTC() },
		Client: &appevents.Client{HTTP: &http.Client{Timeout: 30 * time.Second}}}
}

// MaxRepos is the most repositories of one trigger.
const MaxRepos = 5

// InvalidError is a mistake in what the user gave, in words for them.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return InvalidError{fmt.Sprintf(format, a...)} }

// app is what a trigger needs from one app.
type app interface {
	// check copies the choices for this app from c to keep, with defaults, and
	// names the first mistake.
	check(c domain.EventConfig, keep *domain.EventConfig) error
	// read asks for what can be new. old is what the trigger remembers; next is
	// when to look again (0: the usual time).
	read(ctx context.Context, botID string, c domain.EventConfig, old *memory, now time.Time) (take takeFunc, next time.Duration, err error)
	// sample reads recent events in the order to show them, and says what it
	// looked at.
	sample(ctx context.Context, botID string, c domain.EventConfig, now time.Time) (list []appevents.Event, span string, err error)
}

// takeFunc compares what an app gave with the memory of a trigger, and returns
// what is new.
type takeFunc func(m *memory, now time.Time) []appevents.Event

func (s *Service) app(source string) (app, error) {
	switch source {
	case appevents.GitHub:
		return github{s}, nil
	case appevents.Linear:
		return linear{s}, nil
	case appevents.Email:
		return email{s}, nil
	case appevents.Calendar:
		return calendar{s}, nil
	}
	return nil, invalid("unknown app %q", source)
}

// Normalize checks a trigger and fills defaults. It does not ask the app.
func (s *Service) Normalize(ctx context.Context, c *domain.EventConfig) error {
	c.Source = strings.TrimSpace(c.Source)
	c.URL, c.Signed = "", false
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

// SameSource reports whether two triggers look at the same things, so that
// what one remembers holds for the other. Filters do not matter.
func SameSource(a, b *domain.EventConfig) bool {
	key := func(c *domain.EventConfig) string {
		if c == nil {
			return ""
		}
		k := *c
		k.Filters, k.URL, k.Signed = nil, "", false
		raw, _ := json.Marshal(k)
		return string(raw)
	}
	return key(a) == key(b)
}

// SameFilters reports whether two triggers pick the same events.
func SameFilters(a, b *domain.EventConfig) bool {
	x, _ := json.Marshal(a.Filters)
	y, _ := json.Marshal(b.Filters)
	return string(x) == string(y)
}

// memory is what a trigger remembers, as JSON.
type memory struct {
	// Lists: the events seen, by repository ("" for Linear and mail).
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

// Reading is what one check brought.
type Reading struct {
	// Take compares it with the memory and returns the events that are new
	// and pass the filters, and the memory to keep.
	Take func(mem json.RawMessage, now time.Time) ([]appevents.Event, json.RawMessage)
	// Next is when to look again.
	Next time.Duration
}

// Every is the time between two checks. An app that calls the webhook is
// asked rarely, only for what a lost call would have told.
func Every(c domain.EventConfig) time.Duration {
	switch {
	case c.Signed:
		return 15 * time.Minute
	case c.Source == appevents.Calendar:
		return 5 * time.Minute
	case c.Source == appevents.GitHub && c.AccountID == "":
		return time.Duration(10*max(1, len(c.Repos))) * time.Minute // 60 requests an hour without a sign-in
	}
	return 2 * time.Minute
}

// Polls is false when only webhooks bring the events: a private repository
// without a sign-in.
func Polls(c domain.EventConfig) bool {
	return !(c.Signed && c.AccountID == "" && c.Source == appevents.GitHub)
}

// matching leaves the events that a trigger waits for.
func matching(list []appevents.Event, c domain.EventConfig) []appevents.Event {
	return slices.DeleteFunc(list, func(e appevents.Event) bool { return !e.Matches(c.Events, c.Filters) })
}

// Read asks the app. mem is the memory of the last check.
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

// ErrUnsigned: a webhook call without a valid signature.
var ErrUnsigned = errors.New("the signature is missing or wrong")

// Webhook reads a call of an app. since is when the trigger was made. The
// caller holds the memory.
func (s *Service) Webhook(c domain.EventConfig, secret string, h http.Header, body []byte, mem json.RawMessage, since time.Time) ([]appevents.Event, json.RawMessage, error) {
	var list []appevents.Event
	var err error
	now := s.Now()
	m := load(mem)
	name := ""
	switch c.Source {
	case appevents.GitHub:
		if !appevents.VerifyGitHub(secret, h.Get("X-Hub-Signature-256"), body) {
			return nil, mem, ErrUnsigned
		}
		e, ok, ferr := appevents.FromGitHubWebhook(h.Get("X-GitHub-Event"), body)
		if err = ferr; ok {
			var p struct {
				Repository struct {
					Name string `json:"full_name"`
				} `json:"repository"`
			}
			_ = json.Unmarshal(body, &p)
			i := slices.IndexFunc(c.Repos, func(r string) bool { return strings.EqualFold(r, p.Repository.Name) })
			if i < 0 {
				return nil, mem, nil // a webhook of an organization brings all its repositories
			}
			name, list = c.Repos[i], []appevents.Event{e}
		}
	case appevents.Linear:
		if !appevents.VerifyLinear(secret, h.Get("Linear-Signature"), body, now) {
			return nil, mem, ErrUnsigned
		}
		list, err = appevents.FromLinearWebhook(body)
	default:
		return nil, mem, store.ErrNotFound
	}
	if err != nil {
		return nil, mem, InvalidError{err.Error()}
	}
	if len(list) == 0 {
		return nil, mem, nil
	}
	l := m.list(name)
	if l.Since.IsZero() {
		l.Since = since
	}
	for i := range list {
		list[i].After = "" // the app itself says that it is new
	}
	out := matching(l.Take(list, now), c)
	raw, _ := json.Marshal(m)
	return out, raw, nil
}

// Sample is what the editor shows of a trigger before it is saved.
type Sample struct {
	// Events would have started the routine, the newest first.
	Events []appevents.Event `json:"events"`
	// Seen is how many events of the chosen kinds there were in all.
	Seen int `json:"seen"`
	// Span says what was looked at ("the newest 30 mails").
	Span string `json:"span"`
}

func newestFirst(list []appevents.Event) []appevents.Event {
	slices.SortStableFunc(list, func(a, b appevents.Event) int { return a.At.Compare(b.At) })
	slices.Reverse(list) // of two at the same time, the later one in the list is newer
	return list
}

// Sample reads recent events that the trigger would have met.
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
