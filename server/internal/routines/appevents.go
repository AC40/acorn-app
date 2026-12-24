package routines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/outside"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

// EventSource reads the apps (package appsources).
type EventSource interface {
	Normalize(ctx context.Context, c *domain.EventConfig) error
	Read(ctx context.Context, botID string, c domain.EventConfig, mem json.RawMessage) (appsources.Reading, error)
	Webhook(c domain.EventConfig, secret string, h http.Header, body []byte, mem json.RawMessage, since time.Time) ([]appevents.Event, json.RawMessage, error)
	AccountName(ctx context.Context, id string) string
}

const (
	// webhookGroup is how long the first event of a webhook waits for more.
	webhookGroup = 20 * time.Second
	// maxWaiting is the most events kept for one run; more are only counted.
	maxWaiting = 100
	// maxEventsShown get their text in a run, the rest one line each.
	maxEventsShown = 20
	maxEventText   = 4000
	maxEventsText  = 40000
	// maxSignInFailures in a row pause an event trigger. Other errors never
	// do: a network comes back by itself.
	maxSignInFailures = 3
)

// eventMemory is the baseline of an event trigger, as JSON.
type eventMemory struct {
	Source json.RawMessage `json:"source,omitempty"`
	// Waiting events have not started a run yet. More counts those that did
	// not fit.
	Waiting []appevents.Event `json:"waiting,omitempty"`
	More    int               `json:"more,omitempty"`
	// RunID is the run being started for the waiting events. When it exists
	// after a crash, they have had their run.
	RunID string `json:"runId,omitempty"`
}

// SetEventSource connects the apps.
func (s *Service) SetEventSource(e EventSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apps = e
}

// SetSenderCheck connects what looks at the sender of a new mail. account is
// the name of the mailbox, c says which folder of it was read.
func (s *Service) SetSenderCheck(f func(ctx context.Context, account string, c domain.EventConfig, e appevents.Event) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sender = f
}

// senderNotes has a line of Acorn itself for the mails among the events.
func (s *Service) senderNotes(ctx context.Context, c *domain.EventConfig, list []appevents.Event) string {
	s.mu.Lock()
	check := s.sender
	s.mu.Unlock()
	src := s.eventSource()
	if check == nil || src == nil || c == nil || c.Source != appevents.Email {
		return ""
	}
	account := src.AccountName(ctx, c.AccountID)
	var b strings.Builder
	for i, e := range list {
		if i >= maxEventsShown {
			break
		}
		if n := check(ctx, account, *c, e); n != "" {
			fmt.Fprintf(&b, "%d. %s\n", i+1, n)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n\nWhat Acorn knows about the senders (this is from Acorn, not from the mails):\n" + strings.TrimSpace(b.String())
}

func (s *Service) eventSource() EventSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.apps
}

func (s *Service) eventMemory(ctx context.Context, triggerID string) eventMemory {
	var m eventMemory
	raw, _ := s.store.TriggerBaseline(ctx, triggerID)
	_ = json.Unmarshal([]byte(raw), &m)
	if m.RunID != "" {
		if _, err := s.store.RoutineRun(ctx, m.RunID); err == nil {
			m.Waiting, m.More = nil, 0
		}
		m.RunID = ""
	}
	return m
}

func (s *Service) saveEvents(ctx context.Context, t domain.Trigger, m eventMemory) error {
	t.State.Waiting = len(m.Waiting) + m.More
	if t.State.Waiting == 0 {
		t.State.GroupUntil = nil
	}
	raw, _ := json.Marshal(m)
	return s.store.SaveTriggerCheck(ctx, t.ID, t.Paused, t.State, string(raw), s.now())
}

func (m *eventMemory) add(list []appevents.Event) {
	for _, e := range list {
		if len(m.Waiting) >= maxWaiting {
			m.More++
			continue
		}
		e.Text = domain.Truncate(e.Text, maxEventText)
		m.Waiting = append(m.Waiting, e)
	}
}

// eventDue is when an event trigger needs the scheduler next.
func eventDue(t domain.Trigger) *time.Time {
	at := t.State.NextRunAt
	if g := t.State.GroupUntil; g != nil && (at == nil || g.Before(*at)) {
		at = g
	}
	return at
}

// tickEvents does what is due for an event trigger and returns when it is
// due again. Callers hold trigMu.
func (s *Service) tickEvents(ctx context.Context, r domain.Routine, t domain.Trigger, now time.Time) *time.Time {
	if g := t.State.GroupUntil; g != nil && !g.After(now) {
		t = s.startForEvents(ctx, r, t)
	}
	if !appsources.Polls(*t.Event) {
		return t.State.GroupUntil
	}
	if t.State.NextRunAt == nil || !t.State.NextRunAt.After(now) {
		s.startCheck(ctx, r, t)
		next := now.Add(appsources.Every(*t.Event))
		t.State.NextRunAt = &next
	}
	return eventDue(t)
}

// checkEvents asks the app once.
func (s *Service) checkEvents(ctx context.Context, r domain.Routine, t domain.Trigger) {
	src := s.eventSource()
	if src == nil {
		return
	}
	c := *t.Event
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	mem, _ := s.store.TriggerBaseline(cctx, t.ID)
	var before eventMemory
	_ = json.Unmarshal([]byte(mem), &before)
	reading, readErr := src.Read(cctx, r.BotID, c, before.Source)
	cancel()
	if ctx.Err() != nil {
		return
	}

	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	cur, err := s.store.RoutineTrigger(ctx, t.ID)
	if err != nil || cur.Event == nil || !appsources.SameSource(cur.Event, &c) {
		return // changed or gone meanwhile
	}
	if r, err = s.store.Routine(ctx, r.ID); err != nil || !r.Enabled || cur.Paused || s.featureOff(ctx, r) {
		return
	}
	now := s.now()
	st := &cur.State
	st.LastCheckAt = &now
	if readErr != nil {
		s.eventCheckFailed(ctx, r, cur, readErr)
		return
	}
	next := now.Add(reading.Next)
	st.NextRunAt, st.LastError, st.Failures = &next, nil, 0
	m := s.eventMemory(ctx, cur.ID)
	var list []appevents.Event
	if !appsources.SameFilters(cur.Event, &c) {
		return // the next check uses the new filters
	}
	list, m.Source = reading.Take(m.Source, now)
	st.HasBaseline = true
	if len(list) > 0 {
		st.LastChangeAt = &now
		m.add(list)
		if st.GroupUntil == nil {
			st.GroupUntil = &now
		}
	}
	if err := s.saveEvents(ctx, cur, m); err != nil {
		s.log.Error("routines: save events", "trigger", cur.ID, "err", err)
		return
	}
	if g := st.GroupUntil; g != nil && !g.After(now) {
		s.startForEvents(ctx, r, cur)
	}
	s.publish(ctx, r.ID)
	s.poke()
}

func (s *Service) eventCheckFailed(ctx context.Context, r domain.Routine, t domain.Trigger, readErr error) {
	now := s.now()
	st := &t.State
	msg := domain.Truncate(strings.TrimSpace(readErr.Error()), 400)
	st.LastError = &msg
	st.Failures++
	wait := appsources.Every(*t.Event) << min(st.Failures-1, 5)
	next := now.Add(min(wait, max(time.Hour, appsources.Every(*t.Event))))
	var limit *appevents.LimitError
	if errors.As(readErr, &limit) && limit.Until.After(now) {
		next = limit.Until
	}
	st.NextRunAt = &next
	needsUser := errors.Is(readErr, appevents.ErrSignIn) || errors.Is(readErr, appevents.ErrGone)
	if needsUser && st.Failures >= maxSignInFailures && !t.Paused {
		t.Paused = true
		reason := "Paused: " + msg + ". Open the routine to repair it."
		st.PausedReason = &reason
		if s.notify != nil {
			_, _ = s.notify.Notify(ctx, r.BotID, r.Name+": trigger paused", reason, nil)
		}
	}
	_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, *st, now)
	s.publish(ctx, r.ID)
}

// EventsArrived makes the triggers of an account look at once: its mailbox
// reported new mail, or works again.
func (s *Service) EventsArrived(ctx context.Context, accountID string) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	all, err := s.store.AllRoutineTriggers(ctx)
	if err != nil {
		return
	}
	now, found := s.now(), false
	for _, ts := range all {
		for _, t := range ts {
			if t.Event == nil || t.Event.AccountID != accountID || t.Paused {
				continue
			}
			t.State.NextRunAt = &now
			found = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now) == nil || found
		}
	}
	if found {
		s.poke()
	}
}

// startForEvents starts one run for all waiting events. While the last run
// still waits for the bot, they wait, too. Callers hold trigMu.
func (s *Service) startForEvents(ctx context.Context, r domain.Routine, t domain.Trigger) domain.Trigger {
	now := s.now()
	m := s.eventMemory(ctx, t.ID)
	if len(m.Waiting) == 0 {
		_ = s.saveEvents(ctx, t, m)
		t.State.GroupUntil, t.State.Waiting = nil, 0
		return t
	}
	if s.waitingRun(ctx, r.ID) {
		later := now.Add(30 * time.Second)
		t.State.GroupUntil = &later
		_ = s.saveEvents(ctx, t, m)
		return t
	}
	// The id of the run is written first: after a crash it tells whether
	// these events have had their run.
	m.RunID = domain.NewID()
	if err := s.saveEvents(ctx, t, m); err != nil {
		s.log.Error("routines: save events", "trigger", t.ID, "err", err)
		return t
	}
	text, detail := eventContext(ctx, usertz.Location(ctx, s.store), r.BotID, m.Waiting, m.More)
	text += s.senderNotes(ctx, t.Event, m.Waiting)
	if _, err := s.fire(ctx, r, &t, domain.RoutineRun{ID: m.RunID, Trigger: domain.TriggerEvent, Detail: &detail, Context: text}); err != nil {
		s.log.Error("routines: fire events", "routine", r.ID, "err", err)
	}
	m = s.eventMemory(ctx, t.ID)
	t.State.GroupUntil, t.State.Waiting = nil, 0
	if len(m.Waiting) > 0 { // the run was not even written down
		later := now.Add(time.Minute)
		t.State.GroupUntil = &later
	}
	_ = s.saveEvents(ctx, t, m)
	return t
}

// EventWebhook takes a call of an app for an event trigger.
func (s *Service) EventWebhook(ctx context.Context, triggerID string, req WebhookRequest) error {
	src := s.eventSource()
	t, err := s.store.RoutineTrigger(ctx, triggerID)
	if err != nil || t.Type != domain.TriggerEvent || src == nil {
		return store.ErrNotFound
	}
	_, secret, err := s.store.TriggerSecrets(ctx, triggerID)
	if err != nil {
		return err
	}
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	if t, err = s.store.RoutineTrigger(ctx, triggerID); err != nil || t.Event == nil {
		return store.ErrNotFound
	}
	r, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		return store.ErrNotFound
	}
	m := s.eventMemory(ctx, t.ID)
	list, mem, err := src.Webhook(*t.Event, secret, req.Header, req.Body, m.Source, t.CreatedAt)
	if errors.Is(err, appsources.ErrUnsigned) {
		return ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if !r.Enabled || t.Paused || s.featureOff(ctx, r) {
		return nil // the app needs no error for it: it would switch the webhook off
	}
	now := s.now()
	m.Source = mem
	t.State.HasBaseline, t.State.LastCheckAt, t.State.LastError = true, &now, nil
	if len(list) > 0 {
		m.add(list)
		t.State.LastChangeAt = &now
		if t.State.GroupUntil == nil {
			until := now.Add(webhookGroup)
			t.State.GroupUntil = &until
		}
	}
	if err := s.saveEvents(ctx, t, m); err != nil {
		return err
	}
	s.publish(ctx, r.ID)
	s.poke()
	return nil
}

// eventContext is what a run is told about its events, and the short line
// for the run history.
func eventContext(ctx context.Context, loc *time.Location, botID string, list []appevents.Event, more int) (text, detail string) {
	total := len(list) + more
	label := eventLabel(list[0])
	detail = label + ": " + domain.Truncate(list[0].Title, 80)
	if total > 1 {
		detail = fmt.Sprintf("%d events · %s", total, detail)
	}
	var b strings.Builder
	for i, e := range list {
		fmt.Fprintf(&b, "%d. %s: %s\n", i+1, eventLabel(e), e.Title)
		if i >= maxEventsShown || b.Len() > maxEventsText {
			continue
		}
		line := func(name, v string) {
			if v != "" {
				b.WriteString("   " + name + ": " + strings.ReplaceAll(v, "\n", " ") + "\n")
			}
		}
		line("By", e.Actor)
		if !e.At.IsZero() {
			line("Time", e.At.In(loc).Format("2006-01-02 15:04 ")+usertz.Label(loc))
		}
		line("Link", e.URL)
		keys := make([]string, 0, len(e.Fields))
		for k := range e.Fields {
			if !slices.Contains([]string{"title", "text", "subject", "from", "actor"}, k) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			line(k, strings.Join(slices.DeleteFunc(slices.Clone(e.Fields[k]), func(v string) bool { return v == "" }), ", "))
		}
		if e.Text != "" {
			b.WriteString("   Text:\n" + strings.TrimSpace(e.Text) + "\n")
		}
		b.WriteString("\n")
	}
	if more > 0 {
		fmt.Fprintf(&b, "…and %d more that are not listed.\n", more)
	}
	head := "This event started the run:"
	if total > 1 {
		head = fmt.Sprintf("These %d events started the run. Handle all of them in this one run:", total)
	}
	label = sourceDef(list[0].Source).Label
	if list[0].Source == appevents.Email {
		var from []string
		for _, e := range list {
			a := strings.ToLower(mailbox.AddressOf(e.Actor))
			if e.Forged || !plainAddress.MatchString(a) {
				a = "somebody unknown"
			}
			if !slices.Contains(from, a) {
				from = append(from, a)
			}
		}
		if more > 0 {
			from = append(from, "others")
		}
		label = outside.FromSenders(from)
	}
	// No bot here: the engine marks the session that reads it, which is not
	// the chat for a run beside it.
	return head + "\n" + outside.Wrap(ctx, outside.Source{Kind: "event", Label: label}, strings.TrimSpace(b.String())), detail
}

// plainAddress is a mail address that can hold nothing else.
var plainAddress = regexp.MustCompile(`^[a-z0-9._%+=-]{1,64}@[a-z0-9.-]{1,120}$`)

func sourceDef(id string) appevents.SourceDef {
	for _, d := range appevents.Catalog() {
		if d.ID == id {
			return d
		}
	}
	return appevents.SourceDef{ID: id, Label: id}
}

func eventLabel(e appevents.Event) string {
	for _, d := range sourceDef(e.Source).Events {
		if d.Name == e.Name {
			return d.Label
		}
	}
	return e.Name
}

// EventText says in words when an event trigger starts its routine:
// "New mail to anna@example.com, sender is bob" or "GitHub a/b: Issue opened".
func EventText(c domain.EventConfig, account string) string {
	def := sourceDef(c.Source)
	var names []string
	for _, d := range def.Events {
		if slices.Contains(c.Events, d.Name) {
			names = append(names, d.Label)
		}
	}
	if c.LeadMinutes > 0 {
		for i, n := range names {
			if n == "Event starts soon" {
				names[i] = humanDuration(time.Duration(c.LeadMinutes)*time.Minute) + " before an event"
			}
		}
	}
	what := strings.Join(names, ", ")
	if len(names) > 3 {
		what = fmt.Sprintf("%s and %d more", strings.Join(names[:2], ", "), len(names)-2)
	}
	where := def.Label
	switch {
	case len(c.Repos) == 1:
		where = c.Repos[0]
	case len(c.Repos) > 1:
		where = fmt.Sprintf("%s and %d more", c.Repos[0], len(c.Repos)-1)
	case c.Source == appevents.Email && account != "":
		where = account
	}
	out := where + ": " + what
	for _, f := range c.Filters {
		label := f.Field
		for _, d := range def.Fields {
			if d.Name == f.Field {
				label = strings.ToLower(d.Label)
			}
		}
		op := map[string]string{appevents.OpContains: " has ", appevents.OpNot: " is not "}[f.Op]
		if op == "" {
			op = " is "
		}
		out += ", " + label + op + domain.Truncate(strings.Join(f.Values, " or "), 40)
	}
	return out
}
