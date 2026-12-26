package chief

import (
	"context"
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

// verdict is what the rules say about something the bot wants to tell.
type verdict int

const (
	send  verdict = iota // it reaches the user now
	hold                 // it waits for the brief
	known                // the user has heard it
)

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
		*f = strings.TrimSpace(idRE.ReplaceAllString(*f, ""))
		if err := s.keepForgotten(ctx, bot.ID, f); err != nil {
			return "", err
		}
	}
	t := domain.Told{ID: domain.NewID(), BotID: bot.ID, Title: a.Title, Text: a.Text, WhyNow: a.WhyNow, ActBy: a.ActBy, At: now}
	briefed := false
	if c.WorkList {
		no := ""
		if no, briefed, err = s.matchWork(ctx, c, &t, a.WorkID, turnID, routine == NameDue); err != nil || no != "" {
			return no, err
		}
	}
	wished, err := s.wished(ctx, bot.ID, a.Rule)
	if err != nil {
		return "", err
	}
	if wished && t.WhyNow == "" {
		t.WhyNow = "You asked to hear of this at once." // for the list in the app
	}
	v, why := judge(c, now, recent, t, wished, briefed)
	switch v {
	case known:
		return "Not sent: " + why, nil
	case hold:
		t.State, t.Reason = domain.ToldHeld, why
		if err := s.Store.PutTold(ctx, t); err != nil {
			return "", err
		}
		s.changed(bot.ID)
		return "Kept for the next brief: " + why + " Do not try again.", nil
	}
	return "The user was told.", s.deliver(ctx, bot, turnID, t, a)
}

// matchWork finds the open work that something is about. no is the answer when
// there is nothing to tell. briefed: the last brief had this work, and nothing
// has changed since.
func (s *Service) matchWork(ctx context.Context, c domain.ChiefSettings, t *domain.Told, id, turnID string, due bool) (no string, briefed bool, err error) {
	show := func(w domain.WorkItem) string { return s.fenced(ctx, t.BotID, turnID, []domain.WorkItem{w}) }
	if id != "" {
		w, err := s.own(ctx, t.BotID, id)
		if err != nil {
			return "", false, err
		}
		if w.State != domain.WorkOpen {
			return "Not sent: this work is closed. There is nothing to tell:\n" + show(w), false, nil
		}
		// A text about something else must not count as the reminder.
		if due || mentions(t.Title+" "+t.Text, w) || samePerson(t.Title+" "+t.Text, nameOf(w.Who)) {
			t.WorkID = w.ID
		}
		t.Reminder = due
		if due && t.ActBy == nil && w.Due != nil {
			t.ActBy = domain.Ptr(dueTime(w, t.At.Location()))
		}
	}
	open, err := s.Store.OpenWork(ctx, t.BotID)
	if err != nil {
		return "", false, err
	}
	if t.WorkID == "" {
		if i := slices.IndexFunc(open, func(w domain.WorkItem) bool { return concerns(*t, w) }); i >= 0 {
			t.WorkID = open[i].ID
		} else {
			closed, err := s.Store.ClosedWork(ctx, t.BotID, t.At.AddDate(0, 0, -closedDays))
			if err != nil {
				return "", false, err
			}
			if i := slices.IndexFunc(closed, func(w domain.WorkItem) bool { return alike(w.What+" "+w.Who, t.Title+" "+t.Text) }); i >= 0 {
				return "Not sent: this reads like work that is closed:\n" + show(closed[i]) + "When it is only that, there is nothing to tell. When something new has to be done, put that on the list with work_add and tell it with its id.", false, nil
			}
		}
	}
	last := lastBrief(c, t.At)
	i := slices.IndexFunc(open, func(w domain.WorkItem) bool {
		return concerns(*t, w) && w.Due != nil && w.Due.Before(briefUntil(last)) && w.UpdatedAt.Before(last)
	})
	if i >= 0 && !t.Reminder {
		return "Not sent: the user knows this from the last brief:\n" + show(open[i]) + "Acorn reminds them by itself shortly before it is due. When something about it is different now, change it with work_update first and tell it again.", true, nil
	}
	return "", i >= 0, nil
}

// deliver writes the message, and sends the notification.
func (s *Service) deliver(ctx context.Context, bot domain.Bot, turnID string, t domain.Told, a ask) error {
	body := a.Text
	for _, more := range []string{a.Prepared, a.WhyNow} {
		if more != "" {
			body += "\n\n" + more
		}
	}
	msg := domain.Item{ThreadID: bot.ThreadID, TurnID: domain.StrPtr(turnID), Kind: domain.KindAssistantMessage, Author: threads.BotAuthor(bot), Status: domain.ItemDone,
		Text: domain.Ptr("**" + t.Title + "**\n\n" + body), Data: domain.MustJSON(map[string]any{"told": map[string]string{"id": t.ID}})}
	if err := s.Writer.Create(ctx, &msg); err != nil {
		return err
	}
	t.State, t.ItemID = domain.ToldSent, msg.ID
	if err := s.Store.PutTold(ctx, t); err != nil {
		return err
	}
	if _, err := s.Notify.Notify(ctx, bot.ID, t.Title, body, &msg.ID); err != nil {
		return err
	}
	s.Engine.TellLater(ctx, bot.ID, "You told the user: "+t.Title+". "+t.Text)
	s.changed(bot.ID)
	s.syncDue(ctx, bot.ID) // no reminder on the same day
	return nil
}

// wished reports whether a rule of the user asks to hear of something. The
// bot names the rule, the server looks whether there is one.
func (s *Service) wished(ctx context.Context, botID, rule string) (bool, error) {
	if rule = strings.Trim(strings.TrimSpace(rule), "[]"); rule == "" {
		return false, nil
	}
	l, err := s.Store.Lessons(ctx, botID, maxLessons)
	return slices.ContainsFunc(l, func(x domain.Lesson) bool { return ruleID(x) == rule && x.Kind != domain.FeedbackNotUseful }), err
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

// judge applies the rules. It also says why, except when it is sent.
// wished: the user has asked to hear of such a thing at once. It then needs
// no harm in waiting, but it still keeps to the number and the quiet hours.
// briefed: the last brief had it, so a reminder may give way.
func judge(c domain.ChiefSettings, now time.Time, recent []domain.Told, t domain.Told, wished, briefed bool) (verdict, string) {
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
			return known, "the user was told on " + r.At.In(now.Location()).Format("Mon 2 Jan 15:04") + ": " + r.Title
		}
		if r.State == domain.ToldHeld && t.ActBy == nil && !wished {
			return known, "it already waits for the next brief."
		}
	}
	if wished && (t.ActBy == nil || t.ActBy.After(nextBrief(c, now))) {
		if q, end := quiet(c, now); q {
			return hold, "the user has quiet hours until " + end.Format("15:04") + "."
		}
		if today >= c.Budget {
			return hold, fmt.Sprintf("the %d interruptions of today are used up.", c.Budget)
		}
		return send, ""
	}
	if t.ActBy == nil {
		return hold, "nothing is lost until then."
	}
	by := t.ActBy.In(now.Location())
	if by.Before(now) {
		return hold, "it is too late to act on it."
	}
	next := nextBrief(c, now)
	if by.After(next.Add(afterBrief)) {
		return hold, "the brief at " + next.Format("Mon 15:04") + " is early enough."
	}
	if q, end := quiet(c, now); q && by.After(end.Add(afterBrief)) {
		return hold, "the user has quiet hours until " + end.Format("15:04") + "."
	}
	if t.Reminder && briefed && today >= max(c.Budget-1, 1) {
		return hold, "the user has heard enough today, and the last place is for something urgent."
	}
	if today >= c.Budget && by.Sub(now) > overBudget {
		return hold, fmt.Sprintf("the %d interruptions of today are used up, and this has more than %d hours.", c.Budget, int(overBudget.Hours()))
	}
	return send, ""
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
