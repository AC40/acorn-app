package chief

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
)

// Names of the routines Acorn keeps.
const (
	NameBrief    = "Morning brief"
	NameMail     = "New mail"
	NameSent     = "Sent mail"
	NameCalendar = "Calendar changes"
	NameDue      = "Due work"
)

// mailAccount is an account that a bot may read, and its folder for sent mail.
type mailAccount struct {
	id   string
	sent string // "" = it has none
	away bool   // nobody knows: the mail server did not answer
}

// folderWait bounds the question for the folder of sent mail.
const folderWait = 20 * time.Second

func (s *Service) mailAccounts(ctx context.Context, botID string) ([]mailAccount, error) {
	l, err := s.Mail.ForBot(ctx, botID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, folderWait)
	defer cancel()
	out := make([]mailAccount, len(l))
	for i, a := range l {
		out[i].id = a.ID
		if out[i].sent, err = s.Mail.SentFolder(ctx, a.ID); err != nil {
			out[i].away = true
			s.Log.Warn("chief: the folder for sent mail", "account", a.ID, "err", err)
		}
	}
	return out, nil
}

func event(cfg domain.EventConfig) domain.Trigger {
	return domain.Trigger{Type: domain.TriggerEvent, Event: &cfg}
}

// wanted lists the routines that a bot should have now. have is what it has.
func (s *Service) wanted(ctx context.Context, c domain.ChiefSettings, accounts []mailAccount, have []domain.Routine) ([]domain.RoutineInput, error) {
	loc := s.loc(ctx)
	brief := at(time.Date(2000, 1, 1, 0, 0, 0, 0, loc), c.BriefAt)
	out := []domain.RoutineInput{{Name: NameBrief, Prompt: promptBrief(c.WorkList), Enabled: true, Notify: domain.NotifyAlways,
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleCron,
			Cron: fmt.Sprintf("%d %d * * *", brief.Minute(), brief.Hour()), Timezone: loc.String()}}}}}
	var in, sent []domain.Trigger
	for _, a := range accounts {
		in = append(in, event(domain.EventConfig{Source: appevents.Email, AccountID: a.id, Events: []string{"message.received"}}))
		if a.away {
			sent = append(sent, sentTriggers(have, a.id)...)
		} else if a.sent != "" {
			sent = append(sent, event(domain.EventConfig{Source: appevents.Email, AccountID: a.id, Folder: a.sent, Events: []string{"message.received"}}))
		}
	}
	if len(in) > 0 {
		out = append(out, domain.RoutineInput{Name: NameMail, Prompt: promptMail(c.WorkList), Enabled: true, Notify: domain.NotifyNever, Triggers: in})
	}
	if len(sent) > 0 {
		out = append(out, domain.RoutineInput{Name: NameSent, Prompt: promptSent(c.WorkList), Enabled: true, Notify: domain.NotifyNever, Triggers: sent})
	}
	if s.Calendar(ctx, c.BotID) {
		out = append(out, domain.RoutineInput{Name: NameCalendar, Prompt: promptCalendar(c.WorkList), Enabled: true, Notify: domain.NotifyNever,
			Triggers: []domain.Trigger{event(domain.EventConfig{Source: appevents.Calendar, Events: []string{"event.created", "event.changed"}})}})
	}
	if c.WorkList {
		due, err := s.wantedDue(ctx, c)
		if err != nil {
			return nil, err
		}
		out = append(out, due)
	}
	for i := range out {
		out[i].BotID, out[i].Beside = c.BotID, true
	}
	return out, nil
}

// sentTriggers are those that the routine for sent mail has for an account.
func sentTriggers(have []domain.Routine, account string) (out []domain.Trigger) {
	for _, r := range have {
		if r.Name != NameSent {
			continue
		}
		for _, t := range r.Triggers {
			if t.Event != nil && t.Event.AccountID == account {
				out = append(out, t)
			}
		}
	}
	return out
}

// wantedDue is the routine for due work. With nothing due it rests: it is off
// and keeps its history.
func (s *Service) wantedDue(ctx context.Context, c domain.ChiefSettings) (domain.RoutineInput, error) {
	in := domain.RoutineInput{BotID: c.BotID, Name: NameDue, Prompt: promptDue, Notify: domain.NotifyNever, RoutineOptions: domain.RoutineOptions{Beside: true}}
	_, next, err := s.dueNow(ctx, c, s.Now())
	if !next.IsZero() {
		in.Enabled = true
		in.Triggers = []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleOnce, At: &next}}}
	}
	return in, err
}

// Sync brings the routines of a bot in line with its settings: it makes what
// is missing, puts back what was changed, and removes all when it is off.
func (s *Service) Sync(ctx context.Context, botID string) error {
	// One pass after the other, so that no older answer of a mail server wins.
	// syncMu is not held while they are asked: work is saved meanwhile.
	pass, _ := s.passes.LoadOrStore(botID, &sync.Mutex{})
	pass.(*sync.Mutex).Lock()
	defer pass.(*sync.Mutex).Unlock()
	c, err := s.Settings(ctx, botID)
	if err != nil {
		return err
	}
	var accounts []mailAccount
	if c.On {
		if accounts, err = s.mailAccounts(ctx, botID); err != nil {
			return err
		}
	}

	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	have, err := s.keptRoutines(ctx, botID)
	if err != nil {
		return err
	}
	var want []domain.RoutineInput
	if c.On {
		if want, err = s.wanted(ctx, c, accounts, have); err != nil {
			return err
		}
	}
	return s.reconcile(ctx, have, want)
}

// syncDue sets the next moment for due work, after the work has changed.
func (s *Service) syncDue(ctx context.Context, botID string) {
	if err := s.planDueWork(context.WithoutCancel(ctx), botID); err != nil {
		s.Log.Error("chief: due work", "bot", botID, "err", err)
	}
}

func (s *Service) planDueWork(ctx context.Context, botID string) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	c, err := s.Settings(ctx, botID)
	if err != nil || !c.On || !c.WorkList {
		return err
	}
	have, err := s.keptRoutines(ctx, botID)
	if err != nil {
		return err
	}
	due, err := s.wantedDue(ctx, c)
	if err != nil {
		return err
	}
	have = slices.DeleteFunc(have, func(r domain.Routine) bool { return r.Name != NameDue })
	return s.reconcile(ctx, have, []domain.RoutineInput{due})
}

// keptRoutines are the routines of a bot that Acorn has made for this.
func (s *Service) keptRoutines(ctx context.Context, botID string) ([]domain.Routine, error) {
	l, err := s.Routines.List(ctx, botID)
	return slices.DeleteFunc(l, func(r domain.Routine) bool { return r.CreatedBy != domain.CreatedByChief }), err
}

func (s *Service) reconcile(ctx context.Context, have []domain.Routine, want []domain.RoutineInput) error {
	for _, r := range have {
		i := slices.IndexFunc(want, func(w domain.RoutineInput) bool { return w.Name == r.Name })
		if i < 0 {
			if err := s.Routines.Delete(ctx, r.ID); err != nil {
				return err
			}
			continue
		}
		if p, ok := difference(r, want[i]); ok {
			if _, err := s.Routines.Update(ctx, r.ID, p); err != nil {
				return err
			}
		}
		want = slices.Delete(want, i, i+1)
	}
	for _, w := range want {
		if !w.Enabled {
			continue
		}
		if _, err := s.Routines.Create(ctx, w, domain.CreatedByChief); err != nil {
			return err
		}
	}
	return nil
}

// difference is what has to change in a routine to be as it should; false when
// it is so.
func difference(r domain.Routine, w domain.RoutineInput) (p domain.RoutinePatch, ok bool) {
	if r.Prompt != w.Prompt {
		p.Prompt, ok = &w.Prompt, true
	}
	if r.Notify != w.Notify {
		p.Notify, ok = &w.Notify, true
	}
	if r.Name == NameDue && r.Enabled != w.Enabled { // the user can pause the others
		p.Enabled, ok = &w.Enabled, true
	}
	if w.Enabled && !sameTriggers(r.Triggers, w.Triggers) {
		ts := keepIDs(r.Triggers, w.Triggers)
		p.Triggers, ok = &ts, true
	}
	return p, ok
}

// key is what a trigger does, without its state.
func key(t domain.Trigger) string {
	switch {
	case t.Schedule != nil && t.Schedule.At != nil:
		return "once " + t.Schedule.At.UTC().Truncate(time.Second).Format(time.RFC3339)
	case t.Schedule != nil:
		return "cron " + t.Schedule.Cron + " " + t.Schedule.Timezone
	case t.Event != nil:
		folder := t.Event.Folder
		if t.Event.Source == appevents.Email {
			folder = cmp.Or(folder, "INBOX")
		}
		return strings.Join([]string{t.Event.Source, t.Event.AccountID, folder, strings.Join(slices.Sorted(slices.Values(t.Event.Events)), " ")}, "|")
	}
	return string(t.Type)
}

func sameTriggers(have, want []domain.Trigger) bool {
	keys := func(l []domain.Trigger) map[string]int {
		m := map[string]int{}
		for _, t := range l {
			m[key(t)]++
		}
		return m
	}
	return reflect.DeepEqual(keys(have), keys(want))
}

// keepIDs keeps a trigger that stays the same with what it has seen.
func keepIDs(have, want []domain.Trigger) []domain.Trigger {
	out := make([]domain.Trigger, len(want))
	for i, w := range want {
		out[i] = w
		for _, h := range have {
			if key(h) == key(w) {
				out[i] = h
			}
		}
	}
	return out
}

// SyncAll brings the routines of all bots in line.
func (s *Service) SyncAll(ctx context.Context) {
	all, err := s.Store.Chiefs(ctx)
	if err != nil {
		s.Log.Error("chief: read the settings", "err", err)
		return
	}
	for _, c := range all {
		if !c.On {
			continue
		}
		if err := s.Sync(ctx, c.BotID); err != nil && ctx.Err() == nil {
			s.Log.Error("chief: bring the routines in line", "bot", c.BotID, "err", err)
		}
	}
}

// Poke makes Run look again now: accounts or grants have changed.
func (s *Service) Poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run keeps the routines in line until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		s.SyncAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-t.C:
		}
	}
}

// --- due work ---

const (
	// dueLead is how long before it is due work is raised again.
	dueLead = 2 * time.Hour
	// dayOnlyHour is when work is due that has only a day.
	dayOnlyHour = 18
)

func dueTime(w domain.WorkItem, loc *time.Location) time.Time {
	d := w.Due.In(loc)
	if w.DayOnly {
		return time.Date(d.Year(), d.Month(), d.Day(), dayOnlyHour, 0, 0, 0, loc)
	}
	return d
}

// remindAt is when the user hears about work that is due, or false: the
// brief of that morning is close enough, or they have only just named it.
func remindAt(c domain.ChiefSettings, w domain.WorkItem, loc *time.Location) (time.Time, bool) {
	if w.State != domain.WorkOpen || w.Owner != domain.WorkOfUser || w.Due == nil {
		return time.Time{}, false
	}
	t := dueTime(w, loc).Add(-dueLead)
	// Nobody named a time, the brief of that morning had it, and it is the
	// weekend: nothing makes this afternoon the moment to disturb them.
	if day := t.Weekday(); w.DayOnly && (day == time.Saturday || day == time.Sunday) && w.CreatedAt.Before(at(t, c.BriefAt)) {
		return time.Time{}, false
	}
	if q, _ := quiet(c, t); q || t.Before(at(t, c.BriefAt).Add(dueLead)) || t.Before(w.CreatedAt.Add(time.Hour)) {
		return time.Time{}, false
	}
	return t, true
}

// dueNow lists the work whose reminder is due and that the user has not been
// reminded of.
func (s *Service) dueNow(ctx context.Context, c domain.ChiefSettings, until time.Time) (due []domain.WorkItem, next time.Time, err error) {
	open, err := s.Store.OpenWork(ctx, c.BotID)
	if err != nil {
		return nil, next, err
	}
	now := s.Now()
	told, err := s.Store.ToldSince(ctx, c.BotID, now.AddDate(0, 0, -30))
	if err != nil {
		return nil, next, err
	}
	loc := s.loc(ctx)
	for _, w := range open {
		t, ok := remindAt(c, w, loc)
		if !ok || w.ClaimState == domain.ClaimAsked || dueTime(w, loc).Before(now) || reminded(told, w, t.In(loc)) {
			continue
		}
		if !t.After(until) {
			due = append(due, w)
		} else if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	return due, next, nil
}

// reminded reports whether the user was reminded of this work, or told about
// it on the day of the reminder.
func reminded(told []domain.Told, w domain.WorkItem, day time.Time) bool {
	for _, t := range told {
		if t.WorkID == w.ID && t.Reminder || t.State == domain.ToldSent && sameDay(t.At, day) && concerns(t, w) {
			return true
		}
	}
	return false
}
