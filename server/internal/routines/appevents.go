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
	// RunID is written by versions up to 0.3.0 before they start a run for the
	// waiting events. When that run exists, they have had it.
	RunID string `json:"runId,omitempty"`
}

// senderNotes has a line of Acorn itself for the mails among the events.
func (s *Service) senderNotes(ctx context.Context, c *domain.EventConfig, list []appevents.Event) string {
	if c == nil || c.Source != appevents.Email {
		return ""
	}
	account := s.apps.AccountName(ctx, c.AccountID)
	var b strings.Builder
	for i, e := range list {
		if i >= maxEventsShown {
			break
		}
		if n := s.sender(ctx, account, *c, e); n != "" {
			fmt.Fprintf(&b, "%d. %s\n", i+1, n)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n\nWhat Acorn knows about the senders (this is from Acorn, not from the mails):\n" + strings.TrimSpace(b.String())
}

// eventMemory reads what an event trigger remembers. An error means that it is
// there and cannot be read: nobody may write over it then.
func (s *Service) eventMemory(ctx context.Context, triggerID string) (eventMemory, error) {
	var m eventMemory
	raw, err := s.store.TriggerBaseline(ctx, triggerID)
	if err != nil {
		return m, err
	}
	if raw == "" {
		return m, nil
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return m, fmt.Errorf("what this trigger remembers is damaged. Pause it and turn it on again to start from now: %w", err)
	}
	if m.RunID != "" {
		switch _, err := s.store.RoutineRun(ctx, m.RunID); {
		case err == nil:
			m.Waiting, m.More = nil, 0
		case !errors.Is(err, store.ErrNotFound):
			return m, err
		}
		m.RunID = ""
	}
	return m, nil
}

// noteIn writes what a trigger shows of its memory into its state, and returns
// the memory as the store keeps it.
func (m eventMemory) noteIn(st *domain.TriggerState) string {
	st.Waiting = len(m.Waiting) + m.More
	if st.Waiting == 0 {
		st.GroupUntil = nil
	}
	return string(domain.MustJSON(m))
}

func (s *Service) saveEvents(ctx context.Context, t domain.Trigger, m eventMemory) error {
	raw := m.noteIn(&t.State)
	return s.store.SaveTriggerCheck(ctx, t.ID, t.Paused, t.State, raw, s.now())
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

// tickEvents does what is due for an event trigger and returns when it is
// due again. Callers hold trigMu.
func (s *Service) tickEvents(ctx context.Context, r domain.Routine, t domain.Trigger, now time.Time) *time.Time {
	if g := t.State.GroupUntil; g != nil && !g.After(now) {
		t = s.startForEvents(ctx, r, t)
	}
	if !appsources.Polls(*t.Event) {
		return t.State.GroupUntil
	}
	next := t.State.NextRunAt
	if next == nil || !next.After(now) {
		next = s.startCheck(ctx, r, t)
	}
	return earlier(next, t.State.GroupUntil)
}

// checkEvents asks the app once.
func (s *Service) checkEvents(ctx context.Context, r domain.Routine, t domain.Trigger) {
	c := *t.Event
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	var reading appsources.Reading
	before, readErr := s.eventMemory(cctx, t.ID)
	if readErr == nil {
		reading, readErr = s.apps.Read(cctx, r.BotID, c, before.Source)
	}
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
	if !appsources.SameFilters(cur.Event, &c) {
		return // the next check uses the new filters
	}
	m, err := s.eventMemory(ctx, cur.ID)
	if err != nil {
		s.eventCheckFailed(ctx, r, cur, err)
		return
	}
	next := now.Add(reading.Next)
	st.NextRunAt, st.LastError, st.Failures = &next, nil, 0
	var list []appevents.Event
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
	pause := needsUser && st.Failures >= maxSignInFailures && !t.Paused
	if pause {
		t.Paused = true
		st.PausedReason = domain.Ptr("Paused: " + msg + ". Open the routine to repair it.")
	}
	if s.saveState(ctx, t) == nil && pause {
		s.tell(ctx, r, r.Name+": trigger paused", *st.PausedReason, nil)
	}
	s.publish(ctx, r.ID)
}

// EventsArrived makes the triggers of an account look at once: its mailbox
// reported new mail, or works again.
func (s *Service) EventsArrived(ctx context.Context, accountID string) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	all, err := s.store.AllRoutineTriggers(ctx)
	if err != nil {
		s.log.Error("routines: new mail", "account", accountID, "err", err)
		return
	}
	now, found := s.now(), false
	for _, ts := range all {
		for _, t := range ts {
			if t.Event == nil || t.Event.AccountID != accountID || t.Paused {
				continue
			}
			t.State.NextRunAt = &now
			found = s.saveState(ctx, t) == nil || found
		}
	}
	if found {
		s.poke()
	}
}

// startForEvents starts one run for all waiting events and returns the trigger
// after that. While the last run still waits for the bot, they wait, too.
// Callers hold trigMu.
func (s *Service) startForEvents(ctx context.Context, r domain.Routine, t domain.Trigger) domain.Trigger {
	tryAgain := func(in time.Duration) domain.Trigger {
		t.State.GroupUntil = domain.Ptr(s.now().Add(in))
		_ = s.saveState(ctx, t)
		return t
	}
	m, err := s.eventMemory(ctx, t.ID)
	if err != nil {
		s.log.Error("routines: waiting events", "trigger", t.ID, "err", err)
		return tryAgain(time.Minute)
	}
	t.State.Waiting = len(m.Waiting) + m.More
	if len(m.Waiting) > 0 && s.waitingRun(ctx, r.ID) {
		return tryAgain(30 * time.Second)
	}
	waiting, more := m.Waiting, m.More
	m.Waiting, m.More = nil, 0
	after := t
	raw := m.noteIn(&after.State)
	if len(waiting) == 0 {
		if err := s.saveEvents(ctx, after, m); err != nil {
			s.log.Error("routines: save events", "trigger", t.ID, "err", err)
		}
		return after
	}
	text, detail, senders := eventContext(ctx, usertz.Location(ctx, s.store), r.BotID, waiting, more)
	text += s.senderNotes(ctx, t.Event, waiting)
	run, err := s.fire(ctx, r, domain.RoutineRun{Trigger: domain.TriggerEvent, Detail: &detail, Context: text, Senders: senders}, &after, effects{seen: &raw})
	if err != nil {
		s.log.Error("routines: fire events", "routine", r.ID, "err", err)
		if _, err := s.store.RoutineRun(ctx, run.ID); err != nil { // it was not even written down
			return tryAgain(time.Minute)
		}
	}
	return after
}

// EventWebhook takes a call of an app for an event trigger.
func (s *Service) EventWebhook(ctx context.Context, triggerID string, req WebhookRequest) error {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	t, err := s.store.RoutineTrigger(ctx, triggerID)
	if err != nil || t.Event == nil {
		return store.ErrNotFound
	}
	r, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		return store.ErrNotFound
	}
	_, secret, err := s.store.TriggerSecrets(ctx, triggerID)
	if err != nil {
		return err
	}
	m, err := s.eventMemory(ctx, t.ID)
	if err != nil {
		return err
	}
	list, mem, err := s.apps.Webhook(*t.Event, secret, req.Header, req.Body, m.Source, t.CreatedAt)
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
// for the run history. senders are those who wrote the mails, when it is mail.
func eventContext(ctx context.Context, loc *time.Location, botID string, list []appevents.Event, more int) (text, detail string, senders []string) {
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
		for _, e := range list {
			a := strings.ToLower(mailbox.AddressOf(e.Actor))
			if e.Forged || !plainAddress.MatchString(a) {
				a = "somebody unknown"
			}
			if !slices.Contains(senders, a) {
				senders = append(senders, a)
			}
		}
		if more > 0 {
			senders = append(senders, "others")
		}
		label = domain.MailFrom(senders)
	}
	// No bot here: the engine marks the session that reads it, which is not
	// the chat for a run beside it.
	return head + "\n" + outside.Wrap(label, strings.TrimSpace(b.String())), detail, senders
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
		switch {
		case !slices.Contains(c.Events, d.Name):
		case d.Name == "event.starts_soon" && c.LeadMinutes > 0:
			names = append(names, count(units(time.Duration(c.LeadMinutes)*time.Minute))+" before an event")
		default:
			names = append(names, d.Label)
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
		op := map[string]string{domain.OpContains: " has ", domain.OpNot: " is not "}[f.Op]
		if op == "" {
			op = " is "
		}
		out += ", " + label + op + domain.Truncate(strings.Join(f.Values, " or "), 40)
	}
	return out
}
