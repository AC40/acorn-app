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
	Appointments(ctx context.Context, botID string, until time.Time) (device string, list []appevents.Appointment, err error)
	// Grants lists the kinds of Apple data a bot may use.
	Grants(ctx context.Context, botID string) []string
}

// Mail reads the user's mail accounts (package mailaccounts).
type Mail interface {
	NewMail(ctx context.Context, account, folder string, cur mailbox.Cursor) ([]appevents.Mail, mailbox.Cursor, error)
	RecentMail(ctx context.Context, account, folder string, n int) ([]appevents.Mail, error)
	MailFolders(ctx context.Context, account string) ([]string, error)
	ConnectMail(ctx context.Context, address, user, password, host string, port int) (domain.EventAccount, error)
	DeleteMail(ctx context.Context, account string) error
}

var errNoMail = errors.New("mail is not available on this server")

// Service reads event sources.
type Service struct {
	Store     *store.Store
	Mail      Mail
	Calendars Calendars
	Client    *appevents.Client
	Now       func() time.Time
}

// New returns a service.
func New(st *store.Store, cal Calendars) *Service {
	return &Service{Store: st, Calendars: cal, Now: func() time.Time { return time.Now().UTC() },
		Client: &appevents.Client{HTTP: &http.Client{Timeout: 30 * time.Second}}}
}

// MaxRepos is the most repositories of one trigger.
const MaxRepos = 5

// InvalidError is a mistake in what the user gave, in words for them.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return InvalidError{fmt.Sprintf(format, a...)} }

// Normalize checks a trigger and fills defaults. It does not ask the app.
func (s *Service) Normalize(ctx context.Context, c *domain.EventConfig) error {
	c.Source = strings.TrimSpace(c.Source)
	c.URL, c.Signed = "", false
	if err := appevents.Check(c.Source, c.Events, c.Filters); err != nil {
		return err
	}
	c.Events = slices.Compact(slices.Sorted(slices.Values(c.Events)))
	keep := domain.EventConfig{Source: c.Source, Events: c.Events, Filters: c.Filters}
	if c.Source != appevents.Calendar {
		keep.AccountID = strings.TrimSpace(c.AccountID)
	}
	if keep.AccountID != "" {
		a, err := s.Store.EventAccount(ctx, keep.AccountID)
		if err != nil || a.Source != c.Source {
			return fmt.Errorf("the account of this trigger is not there any more; pick another one")
		}
	}
	switch c.Source {
	case appevents.GitHub:
		for _, r := range c.Repos {
			if strings.TrimSpace(r) == "" {
				continue
			}
			r, err := appevents.ParseRepo(r)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(keep.Repos, func(x string) bool { return strings.EqualFold(x, r) }) {
				keep.Repos = append(keep.Repos, r)
			}
		}
		if len(keep.Repos) == 0 {
			return errors.New("pick a repository, written as owner/name")
		}
		if len(keep.Repos) > MaxRepos {
			return fmt.Errorf("a trigger can look at %d repositories at most", MaxRepos)
		}
	case appevents.Linear:
		if keep.AccountID == "" {
			return errors.New("connect Linear first")
		}
	case appevents.Email:
		if keep.AccountID == "" {
			return errors.New("connect a mailbox first")
		}
		if keep.Folder = strings.TrimSpace(c.Folder); keep.Folder == "" {
			keep.Folder = "INBOX"
		}
	case appevents.Calendar:
		if slices.Contains(c.Events, "event.starts_soon") {
			keep.LeadMinutes = cmp.Or(c.LeadMinutes, 15)
			if keep.LeadMinutes < 5 || keep.LeadMinutes > 24*60 {
				return errors.New("\"starts soon\" can be 5 minutes to 24 hours before the start")
			}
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

// Read asks the app. mem is the memory of the last check.
func (s *Service) Read(ctx context.Context, botID string, c domain.EventConfig, mem json.RawMessage) (Reading, error) {
	r := Reading{Next: Every(c)}
	pick := func(list []appevents.Event) []appevents.Event {
		return slices.DeleteFunc(list, func(e appevents.Event) bool { return !e.Matches(c.Events, c.Filters) })
	}
	take := func(f func(m *memory, now time.Time) []appevents.Event) {
		r.Take = func(raw json.RawMessage, now time.Time) ([]appevents.Event, json.RawMessage) {
			m := load(raw)
			out := pick(f(m, now))
			m.Checked = now
			raw, _ = json.Marshal(m)
			return out, raw
		}
	}
	old, now := load(mem), s.Now()
	switch c.Source {
	case appevents.GitHub:
		token, err := s.secret(ctx, c.AccountID)
		if err != nil {
			return r, err
		}
		lists := make([][]appevents.Event, len(c.Repos))
		for i, repo := range c.Repos {
			if lists[i], err = s.Client.GitHub(ctx, token, repo, c.Events); err != nil {
				return r, err
			}
		}
		take(func(m *memory, now time.Time) (out []appevents.Event) {
			for i, repo := range c.Repos {
				out = append(out, m.list(repo).Take(lists[i], now)...)
			}
			return out
		})
	case appevents.Linear:
		key, err := s.secret(ctx, c.AccountID)
		if err != nil {
			return r, err
		}
		// Some minutes twice: a change can show up late in the API.
		since := now.Add(-10 * time.Minute)
		if !old.Checked.IsZero() && old.Checked.Add(-10*time.Minute).Before(since) {
			since = old.Checked.Add(-10 * time.Minute)
		}
		list, err := s.Client.Linear(ctx, key, since)
		if err != nil {
			return r, err
		}
		take(func(m *memory, now time.Time) []appevents.Event { return m.list("").Take(list, now) })
	case appevents.Email:
		if s.Mail == nil {
			return r, errNoMail
		}
		mails, cur, err := s.Mail.NewMail(ctx, c.AccountID, cmp.Or(c.Folder, "INBOX"), old.Mail)
		if err != nil {
			return r, err
		}
		if cur.LastUID > 0 && len(mails) >= 50 {
			r.Next = 10 * time.Second // there is more
		}
		take(func(m *memory, now time.Time) []appevents.Event {
			l := m.list("")
			if l.Since.IsZero() { // the cursor already leaves out old mail
				l.Since = now
			}
			var list []appevents.Event
			for _, x := range mails {
				e := x.Event()
				e.At = time.Time{} // the date in a mail can be anything
				list = append(list, e)
			}
			m.Mail = cur
			out := l.Take(list, now)
			for i := range out {
				j := slices.IndexFunc(mails, func(x appevents.Mail) bool { return "mail:"+x.ID == out[i].Key })
				out[i].At = mails[j].At
			}
			return out
		})
	case appevents.Calendar:
		if s.Calendars == nil {
			return r, errors.New("calendars are not available on this server")
		}
		until := now.Add(appevents.CalendarWindow)
		device, list, err := s.Calendars.Appointments(ctx, botID, until)
		if err != nil {
			return r, err
		}
		lead := time.Duration(c.LeadMinutes) * time.Minute
		if lead > 0 {
			for _, a := range list { // be there when the next one is due
				if d := a.Start.Add(-lead).Sub(now); !a.AllDay && d > 0 && d < r.Next {
					r.Next = d + time.Second
				}
			}
		}
		take(func(m *memory, now time.Time) []appevents.Event {
			return m.Calendar.Take(device, list, now, until, lead)
		})
	default:
		return r, fmt.Errorf("unknown app %q", c.Source)
	}
	return r, nil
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
	out := slices.DeleteFunc(l.Take(list, now), func(e appevents.Event) bool { return !e.Matches(c.Events, c.Filters) })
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

// Sample reads recent events that the trigger would have met.
func (s *Service) Sample(ctx context.Context, botID string, c domain.EventConfig) (Sample, error) {
	out := Sample{Events: []appevents.Event{}}
	if err := s.Normalize(ctx, &c); err != nil {
		return out, InvalidError{err.Error()}
	}
	var list []appevents.Event
	now := s.Now()
	switch c.Source {
	case appevents.GitHub:
		token, err := s.secret(ctx, c.AccountID)
		if err != nil {
			return out, err
		}
		for _, repo := range c.Repos {
			es, err := s.Client.GitHub(ctx, token, repo, c.Events)
			if err != nil {
				return out, err
			}
			list = append(list, es...)
		}
		out.Span = "the latest activity"
	case appevents.Linear:
		key, err := s.secret(ctx, c.AccountID)
		if err != nil {
			return out, err
		}
		if list, err = s.Client.Linear(ctx, key, now.Add(-14*24*time.Hour)); err != nil {
			return out, err
		}
		out.Span = "the last 14 days"
	case appevents.Email:
		if s.Mail == nil {
			return out, errNoMail
		}
		ms, err := s.Mail.RecentMail(ctx, c.AccountID, cmp.Or(c.Folder, "INBOX"), 30)
		if err != nil {
			return out, err
		}
		for _, m := range ms {
			list = append(list, m.Event())
		}
		out.Span = "the newest 30 mails"
	case appevents.Calendar:
		if s.Calendars == nil {
			return out, errors.New("calendars are not available on this server")
		}
		_, dates, err := s.Calendars.Appointments(ctx, botID, now.Add(14*24*time.Hour))
		if err != nil {
			return out, err
		}
		list = appevents.Preview(dates, c.Events[0])
		slices.Reverse(list) // the next one first
		out.Span = "the next 14 days"
	}
	if c.Source != appevents.Calendar {
		slices.SortStableFunc(list, func(a, b appevents.Event) int { return a.At.Compare(b.At) })
	}
	slices.Reverse(list)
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
