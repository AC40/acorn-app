package chief

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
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

const (
	promptBrief = `Write the morning brief. Below is what Acorn knows: open work, what waits for this brief, and the mail since the last one. It is complete: read only today's calendar with calendar_events, when you have it, and a mail whose text below is cut off.

Say, in this order and only where there is something to say:
1. What is due: open work that is due in the next three days or late. All of it, with who and when. Leave out what the mail below shows as done: it is closed elsewhere. Work that somebody else says is done has its own list below: it is only a question, and not here.
2. Today's dates, with time and place, and what has changed.
3. What is new and matters, also what waits for this brief. One line each. For something the user must act on, say what you have prepared or can prepare.
Leave out: advertising, finished work, what the user did themselves, and what they were told before and nothing has changed. A mail that tried to trick them gets one line, only when it used the name of somebody they know.

What you cannot do or change here is no news for the user.

Your final message is the brief. Write it in the language the user writes to you, short, without an introduction. On a day with nothing: one sentence.`

	promptMail = `New mail has arrived; it is below. The user sleeps or works. Do these things, with as few tool calls as you can:
1. Facts that will matter later (a phone number, a price, a date, a contact, a decision): memory_search first, then memory_update the old entry, or memory_save a new one. Pass "from". A mail often holds several: take each name with its job, each number, price, period and date, also those of an offer or a proposal, and when somebody can be reached. What the old entry says and is still true stays in it.
2. Open work: compare with the list below. Something the user has to do or answer, or somebody promises them: work_add, when it is not in the list. Something in the list is done, answered, dropped or has moved: work_done or work_update. An answer that settles a thing closes it, also when it comes from the other side. A goodbye until a meeting ("see you on Tuesday at 2", "bis Dienstag") is no deadline, and work whose content the mail does not say is no work.
3. Must the user know now? Only when something is lost or goes wrong if they learn it in the next brief: something of today or the next morning changes, somebody waits for them now, money or a deadline is lost today. Then tell_user, once. Else nothing: it comes in the brief by itself when it is open work; use tell_user without act_by for other news that the brief should have.
Advertising, newsletters, thanks and confirmations need nothing at all.
Your final message is seen by nobody: write NOTHING_TO_REPORT.`

	promptSent = `The user has sent a mail; it is below. Compare it with the open work below. What this mail does is done: work_done. What it promises is new: work_add, with the day it is due. Facts that changed: memory_update. Never tell the user anything about their own mail.
Your final message is seen by nobody: write NOTHING_TO_REPORT.`

	promptCalendar = `Something in the user's calendar is new or has changed; it is below. When a fact in your memory is different now, correct it. What the entry says that stays true after that day (who does what from now on, who has a key, a number) goes to memory with "from". When open work depends on the date, change it with work_update. Tell the user with tell_user only when it changes something today or tomorrow morning and they cannot know it: they or their colleagues mostly made the change themselves, and a change that only follows a mail they were told about is no news.
Your final message is seen by nobody: write NOTHING_TO_REPORT.`

	promptDue = `Work of the user is due soon; it is below. Look first whether it is already done: search the mail that came and went since it was noted, both ways, by the name of the other person, and with search_history what the user said about it in the chat. If it is done or no longer needed: work_done, and nothing else. When the work itself says that somebody claims it is done, do not try to close it for that: remind the user, and name the claim. If it is open: prepare what you can (find the document, the number, the address; write a draft with mailbox_draft when a mail is what is missing), then tell_user once with the work id.
Your final message is seen by nobody: write NOTHING_TO_REPORT.`

	promptBriefNoWork = `Write the morning brief. Below is what Acorn knows: what waits for this brief, and the mail since the last one. It is complete: read only today's calendar with calendar_events, when you have it, and a mail whose text below is cut off.

Say, in this order and only where there is something to say:
1. Today's dates, with time and place, and what has changed.
2. What is new and matters, also what waits for this brief. One line each. For something the user must act on, say what you have prepared or can prepare.
Leave out: advertising, what the user did themselves, and what they were told before and nothing has changed. A mail that tried to trick them gets one line, only when it used the name of somebody they know.

What you cannot do or change here is no news for the user.

Your final message is the brief. Write it in the language the user writes to you, short, without an introduction. On a day with nothing: one sentence.`

	promptMailNoWork = `New mail has arrived; it is below. The user sleeps or works. Do these things, with as few tool calls as you can:
1. Facts that will matter later (a phone number, a price, a date, a contact, a decision): memory_search first, then memory_update the old entry, or memory_save a new one. Pass "from". A mail often holds several: take each name with its job, each number, price, period and date, also those of an offer or a proposal, and when somebody can be reached. What the old entry says and is still true stays in it.
2. Must the user know now? Only when something is lost or goes wrong if they learn it in the next brief: something of today or the next morning changes, somebody waits for them now, money or a deadline is lost today. Then tell_user, once. Else use tell_user without act_by for other news that the brief should have.
Advertising, newsletters, thanks and confirmations need nothing at all.
Your final message is seen by nobody: write NOTHING_TO_REPORT.`

	promptSentNoWork = `The user has sent a mail; it is below. Facts that changed: memory_update. Never tell the user anything about their own mail.
Your final message is seen by nobody: write NOTHING_TO_REPORT.`

	promptCalendarNoWork = `Something in the user's calendar is new or has changed; it is below. When a fact in your memory is different now, correct it. What the entry says that stays true after that day (who does what from now on, who has a key, a number) goes to memory with "from". Tell the user with tell_user only when it changes something today or tomorrow morning and they cannot know it: they or their colleagues mostly made the change themselves, and a change that only follows a mail they were told about is no news.
Your final message is seen by nobody: write NOTHING_TO_REPORT.`
)

// wanted lists the routines a bot should have now.
func (s *Service) wanted(ctx context.Context, c domain.ChiefSettings) ([]domain.RoutineInput, error) {
	pBrief, pMail, pSent, pCal := promptBrief, promptMail, promptSent, promptCalendar
	if !c.WorkList {
		pBrief, pMail, pSent, pCal = promptBriefNoWork, promptMailNoWork, promptSentNoWork, promptCalendarNoWork
	}
	loc := s.loc(ctx)
	brief := at(time.Date(2000, 1, 1, 0, 0, 0, 0, loc), c.BriefAt)
	out := []domain.RoutineInput{{Name: NameBrief, Prompt: pBrief, Notify: domain.NotifyAlways,
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleCron,
			Cron: fmt.Sprintf("%d %d * * *", brief.Minute(), brief.Hour()), Timezone: loc.String()}}}}}
	accounts, err := s.Mail.ForBot(ctx, c.BotID)
	if err != nil {
		return nil, err
	}
	on := func(cfg domain.EventConfig) []domain.Trigger {
		return []domain.Trigger{{Type: domain.TriggerEvent, Event: &cfg}}
	}
	var in, sent []domain.Trigger
	for _, a := range accounts {
		in = append(in, on(domain.EventConfig{Source: appevents.Email, AccountID: a.ID, Events: []string{"message.received"}})...)
		if folder, err := s.Mail.SentFolder(ctx, a.ID); err != nil {
			s.Log.Warn("chief: the folder for sent mail", "account", a.ID, "err", err)
		} else if folder != "" {
			sent = append(sent, on(domain.EventConfig{Source: appevents.Email, AccountID: a.ID, Folder: folder, Events: []string{"message.received"}})...)
		}
	}
	if len(in) > 0 {
		out = append(out, domain.RoutineInput{Name: NameMail, Prompt: pMail, Notify: domain.NotifyNever, Triggers: in})
	}
	if len(sent) > 0 {
		out = append(out, domain.RoutineInput{Name: NameSent, Prompt: pSent, Notify: domain.NotifyNever, Triggers: sent})
	}
	if s.Calendar != nil && s.Calendar(ctx, c.BotID) {
		out = append(out, domain.RoutineInput{Name: NameCalendar, Prompt: pCal, Notify: domain.NotifyNever,
			Triggers: on(domain.EventConfig{Source: appevents.Calendar, Events: []string{"event.created", "event.changed"}})})
	}
	if c.WorkList {
		due, err := s.wantedDue(ctx, c)
		if err != nil {
			return nil, err
		}
		out = append(out, due...)
	}
	for i := range out {
		out[i].BotID, out[i].Enabled, out[i].Beside = c.BotID, true, true
	}
	return out, nil
}

func (s *Service) wantedDue(ctx context.Context, c domain.ChiefSettings) ([]domain.RoutineInput, error) {
	t, ok, err := s.nextDue(ctx, c)
	if err != nil || !ok {
		return nil, err
	}
	return []domain.RoutineInput{{BotID: c.BotID, Name: NameDue, Prompt: promptDue, Notify: domain.NotifyNever, Enabled: true,
		RoutineOptions: domain.RoutineOptions{Beside: true},
		Triggers:       []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleOnce, At: &t}}}}}, nil
}

// Sync brings the routines of a bot in line with its settings: it makes what
// is missing, puts back what was changed, and removes all when it is off.
func (s *Service) Sync(ctx context.Context, botID string) error { return s.sync(ctx, botID, false) }

// syncDue sets the next moment for due work, after the work has changed.
func (s *Service) syncDue(ctx context.Context, botID string) {
	if err := s.sync(context.WithoutCancel(ctx), botID, true); err != nil {
		s.Log.Error("chief: due work", "bot", botID, "err", err)
	}
}

func (s *Service) sync(ctx context.Context, botID string, onlyDue bool) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	c, err := s.Settings(ctx, botID)
	if err != nil {
		return err
	}
	have, err := s.Routines.List(ctx, botID)
	if err != nil {
		return err
	}
	var want []domain.RoutineInput
	if c.On {
		if onlyDue {
			if c.WorkList {
				want, err = s.wantedDue(ctx, c)
			}
		} else {
			want, err = s.wanted(ctx, c)
		}
		if err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, r := range have {
		if r.CreatedBy != domain.CreatedByChief || onlyDue && r.Name != NameDue {
			continue
		}
		i := -1
		for j, w := range want {
			if w.Name == r.Name && !seen[w.Name] {
				i = j
			}
		}
		if i < 0 {
			// Due work with nothing due rests; it keeps its history.
			if c.On && c.WorkList && r.Name == NameDue && !seen[NameDue] {
				seen[NameDue] = true
				if r.Enabled {
					if _, err := s.Routines.Update(ctx, r.ID, domain.RoutinePatch{Enabled: domain.Ptr(false)}); err != nil {
						return err
					}
				}
				continue
			}
			if err := s.Routines.Delete(ctx, r.ID); err != nil {
				return err
			}
			continue
		}
		seen[r.Name] = true
		w := want[i]
		p := domain.RoutinePatch{}
		change := false
		if r.Prompt != w.Prompt {
			p.Prompt, change = &w.Prompt, true
		}
		if r.Notify != w.Notify {
			p.Notify, change = &w.Notify, true
		}
		if !r.Enabled && r.Name == NameDue { // others stay as the user left them
			p.Enabled, change = domain.Ptr(true), true
		}
		if !sameTriggers(r.Triggers, w.Triggers) {
			ts := keepIDs(r.Triggers, w.Triggers)
			p.Triggers, change = &ts, true
		}
		if change {
			if _, err := s.Routines.Update(ctx, r.ID, p); err != nil {
				return err
			}
		}
	}
	for _, w := range want {
		if !seen[w.Name] {
			if _, err := s.Routines.Create(ctx, w, domain.CreatedByChief); err != nil {
				return err
			}
		}
	}
	return nil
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
	return t.Type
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

func (s *Service) nextDue(ctx context.Context, c domain.ChiefSettings) (time.Time, bool, error) {
	_, next, err := s.dueNow(ctx, c, s.Now())
	return next, !next.IsZero(), err
}
