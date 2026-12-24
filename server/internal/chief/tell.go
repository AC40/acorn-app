package chief

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/threads"
)

// The rules for an interruption. A model asks for one; these decide.

const (
	// afterBrief: what can still be done this long after the next brief
	// waits for it.
	afterBrief = 90 * time.Minute
	// overBudget: with the budget used up, only what is lost this soon still
	// comes through. A silent bot is worse than one too many.
	overBudget = 3 * time.Hour
	// sameThing is how long a thing with the same words counts as told.
	sameThing = 48 * time.Hour
)

// idRE finds ids of work and memories, which mean nothing to the user.
var idRE = regexp.MustCompile(`(?i) ?[(\[]?(?:\b(?:work|memory)?[ _-]?id:? *)?\b01[0-9A-HJKMNP-TV-Z]{24}\b[)\]]?`)

// ask is what the bot wants to tell.
type ask struct {
	Title, Text, WhyNow, Prepared string
	WorkID                        string
	ActBy                         *time.Time
	// Rule is the id of a lesson by which the user wants to hear of it.
	Rule string
}

// tell decides about one thing: it reaches the user now, waits for the
// brief, or is left out because they know it. The answer is for the bot.
func (s *Service) tell(ctx context.Context, bot domain.Bot, turnID, routine string, a ask) (string, error) {
	s.tellMu.Lock()
	defer s.tellMu.Unlock()
	c, err := s.Settings(ctx, bot.ID)
	if err != nil {
		return "", err
	}
	now := s.Now().In(s.loc(ctx))
	recent, err := s.Store.ToldSince(ctx, bot.ID, now.AddDate(0, 0, -7))
	if err != nil {
		return "", err
	}
	for _, f := range []*string{&a.Title, &a.Text, &a.WhyNow, &a.Prepared} {
		*f = idRE.ReplaceAllString(*f, "")
		if err := s.keepForgotten(ctx, bot.ID, f); err != nil {
			return "", err
		}
	}
	t := domain.Told{ID: domain.NewID(), BotID: bot.ID, Title: strings.TrimSpace(a.Title), Text: strings.TrimSpace(a.Text), WhyNow: strings.TrimSpace(a.WhyNow),
		WorkID: a.WorkID, ActBy: a.ActBy, At: now}
	var w domain.WorkItem
	var briefed bool
	if !c.WorkList {
		t.WorkID = ""
	} else {
		if a.WorkID != "" {
			w, err := s.Store.Work(ctx, a.WorkID)
			if err != nil || w.BotID != bot.ID {
				return "", errors.New("there is no open work with this id; look at work_list")
			}
			if routine != NameDue && w.State == domain.WorkOpen && !mentions(t.Title+" "+t.Text, w) && !samePerson(t.Title+" "+t.Text, nameOf(w.Who)) {
				t.WorkID = "" // it is about something else, and must not count as the reminder
			}
			if w.State != domain.WorkOpen {
				return "Not sent: this work is closed (" + w.Closed + "). There is nothing to tell.", nil
			}
			t.Reminder = routine == NameDue
			if t.ActBy == nil && w.Due != nil && t.Reminder {
				d := dueTime(w, now.Location())
				t.ActBy = &d
			}
		}
		if t.WorkID == "" {
			if w, ok := s.about(ctx, t); ok {
				t.WorkID = w.ID
			} else if w, ok := s.settled(ctx, t); ok {
				return "Not sent: this reads like work that is closed (" + w.What + ": " + w.Closed + "). When it is only that, there is nothing to tell. When something new has to be done, put that on the list with work_add and tell it with its id.", nil
			}
		}
		w, briefed, err = s.inBrief(ctx, c, now, t)
		if err != nil {
			return "", err
		}
		if !t.Reminder {
			if briefed {
				return "Not sent: the user knows this from the last brief (" + w.What + "), and Acorn reminds them by itself shortly before it is due. When something about it is different now, change it with work_update first and tell it again.", nil
			}
		}
	}
	wished := s.wished(ctx, bot.ID, a.Rule)
	if wished && t.WhyNow == "" {
		t.WhyNow = "You asked to hear of this at once."
	}
	verdict, why := judge(c, now, recent, t, wished, briefed)
	switch verdict {
	case "known":
		return "Not sent: " + why, nil
	case domain.ToldHeld:
		t.State, t.Reason = domain.ToldHeld, why
		if err := s.Store.PutTold(ctx, t); err != nil {
			return "", err
		}
		s.changed(bot.ID)
		return "Kept for the next brief: " + why + " Do not try again.", nil
	}
	body := t.Text
	if p := strings.TrimSpace(a.Prepared); p != "" {
		body += "\n\n" + p
	}
	if t.WhyNow != "" {
		body += "\n\n" + t.WhyNow
	}
	t.State = domain.ToldSent
	msg := domain.Item{ThreadID: bot.ThreadID, TurnID: domain.StrPtr(turnID), Kind: domain.KindAssistantMessage, Author: threads.BotAuthor(bot), Status: domain.ItemDone,
		Text: domain.Ptr("**" + t.Title + "**\n\n" + body), Data: domain.MustJSON(map[string]any{"told": map[string]string{"id": t.ID}})}
	if err := s.Writer.Create(ctx, &msg); err != nil {
		return "", err
	}
	t.ItemID = msg.ID
	if err := s.Store.PutTold(ctx, t); err != nil {
		return "", err
	}
	if _, err := s.Notify.Notify(ctx, bot.ID, t.Title, body, &msg.ID); err != nil {
		return "", err
	}
	if s.TellLater != nil {
		s.TellLater(ctx, bot.ID, "You told the user: "+t.Title+". "+t.Text)
	}
	s.changed(bot.ID)
	if c.WorkList {
		s.syncDue(ctx, bot.ID) // no reminder on the same day
	}
	return "The user was told.", nil
}

// wished reports whether a rule of the user asks to hear of something. The
// bot names the rule, the server looks whether there is one.
func (s *Service) wished(ctx context.Context, botID, rule string) bool {
	if rule = strings.Trim(strings.TrimSpace(rule), "[]"); rule == "" {
		return false
	}
	l, err := s.Store.Lessons(ctx, botID, maxLessons)
	return err == nil && slices.ContainsFunc(l, func(x domain.Lesson) bool { return ruleID(x) == rule && x.Kind != domain.FeedbackNotUseful })
}

// about finds the open work that something is about, when the bot did not say.
func (s *Service) about(ctx context.Context, t domain.Told) (domain.WorkItem, bool) {
	open, _ := s.Store.OpenWork(ctx, t.BotID)
	for _, w := range open {
		if concerns(t, w) {
			return w, true
		}
	}
	return domain.WorkItem{}, false
}

// settled finds work closed in the last days that a text tells as it was.
func (s *Service) settled(ctx context.Context, t domain.Told) (domain.WorkItem, bool) {
	l, _ := s.Store.ClosedWork(ctx, t.BotID, t.At.AddDate(0, 0, -closedDays))
	for _, w := range l {
		if alike(w.What+" "+w.Who, t.Title+" "+t.Text) {
			return w, true
		}
	}
	return domain.WorkItem{}, false
}

// concerns reports whether something the user was told is about this work.
func concerns(t domain.Told, w domain.WorkItem) bool {
	return t.WorkID == w.ID || together(t, w) || t.WorkID == "" && alike(w.What+" "+w.Who, t.Title+" "+t.Text)
}

// together: one run told the user and noted the work, with the same end. The
// id that the bot named can be that of other work of the same person.
func together(t domain.Told, w domain.WorkItem) bool {
	return t.ActBy != nil && w.Due != nil && !w.DayOnly && t.ActBy.Sub(*w.Due).Abs() <= time.Hour &&
		min(t.At.Sub(w.CreatedAt).Abs(), t.At.Sub(w.UpdatedAt).Abs()) <= 10*time.Minute
}

// inBrief finds the open work that something is about, when the last brief
// had it and nothing has changed since.
func (s *Service) inBrief(ctx context.Context, c domain.ChiefSettings, now time.Time, t domain.Told) (domain.WorkItem, bool, error) {
	open, err := s.Store.OpenWork(ctx, c.BotID)
	if err != nil {
		return domain.WorkItem{}, false, err
	}
	last := lastBrief(c, now)
	until := briefUntil(last)
	for _, w := range open {
		if concerns(t, w) && w.Due != nil && w.Due.Before(until) && w.UpdatedAt.Before(last) {
			return w, true, nil
		}
	}
	return domain.WorkItem{}, false, nil
}

// judge applies the rules. It returns "sent", "held" or "known", and why.
// wished: the user has asked to hear of such a thing at once. It then needs
// no harm in waiting, but it still keeps to the number and the quiet hours.
// briefed: the last brief had it, so a reminder may give way.
func judge(c domain.ChiefSettings, now time.Time, recent []domain.Told, t domain.Told, wished, briefed bool) (string, string) {
	today := 0
	for _, r := range recent {
		if r.State == domain.ToldSent && r.At.In(now.Location()).Format(time.DateOnly) == now.Format(time.DateOnly) {
			today++
		}
		same := r.WorkID != "" && r.WorkID == t.WorkID && (r.Reminder == t.Reminder && now.Sub(r.At) < sameThing || t.Reminder && r.State == domain.ToldSent && sameDay(r.At, now)) ||
			now.Sub(r.At) < sameThing && alike(r.Title+" "+r.Text, t.Title+" "+t.Text)
		if !same {
			continue
		}
		if r.State == domain.ToldSent {
			return "known", "the user was told on " + r.At.In(now.Location()).Format("Mon 2 Jan 15:04") + ": " + r.Title
		}
		if r.State == domain.ToldHeld && t.ActBy == nil && !wished {
			return "known", "it already waits for the next brief."
		}
	}
	if wished && (t.ActBy == nil || t.ActBy.After(nextBrief(c, now))) {
		if q, end := quiet(c, now); q {
			return domain.ToldHeld, "the user has quiet hours until " + end.Format("15:04") + "."
		}
		if today >= c.Budget {
			return domain.ToldHeld, fmt.Sprintf("the %d interruptions of today are used up.", c.Budget)
		}
		return domain.ToldSent, ""
	}
	if t.ActBy == nil {
		return domain.ToldHeld, "nothing is lost until then."
	}
	by := t.ActBy.In(now.Location())
	if by.Before(now) {
		return domain.ToldHeld, "it is too late to act on it."
	}
	next := nextBrief(c, now)
	if by.After(next.Add(afterBrief)) {
		return domain.ToldHeld, "the brief at " + next.Format("Mon 15:04") + " is early enough."
	}
	if q, end := quiet(c, now); q && by.After(end.Add(afterBrief)) {
		return domain.ToldHeld, "the user has quiet hours until " + end.Format("15:04") + "."
	}
	if t.Reminder && briefed && today >= max(c.Budget-1, 1) {
		return domain.ToldHeld, "the user has heard enough today, and the last place is for something urgent."
	}
	if today >= c.Budget && by.Sub(now) > overBudget {
		return domain.ToldHeld, fmt.Sprintf("the %d interruptions of today are used up, and this has more than %d hours.", c.Budget, int(overBudget.Hours()))
	}
	return domain.ToldSent, ""
}

// alike reports whether two texts are about the same thing: most of the
// telling words and numbers of the shorter one are in the other.
func alike(a, b string) bool {
	x, y := telling(a), telling(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) < 4 {
		return false
	}
	n := 0
	for w := range x {
		if y[w] {
			n++
		}
	}
	return float64(n) >= 0.7*float64(len(x))
}

func telling(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if r := []rune(w); len(r) > 3 || len(r) > 1 && unicode.IsDigit(r[0]) {
			out[w] = true
		}
	}
	return out
}
