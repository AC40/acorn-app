package chief

// What the check and the bot get to read about a piece of work.

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

var quoteMarks = strings.NewReplacer("“", "'", "”", "'", "„", "'", "\"", "'", "«", "'", "»", "'")

// titleOf is what is to be done, in one line that cannot end its own quotes.
func titleOf(w domain.WorkItem) string {
	return quoteMarks.Replace(strings.Join(strings.Fields(w.What), " "))
}

// otherWork names the other open work, for a change in the chat: the check has
// to see which one the user means. Comparing words would miss "the tax" and
// "the VAT return", so it gets all, those of the user first: no mail can push
// them out.
func (s *Service) otherWork(ctx context.Context, call tools.Call, w domain.WorkItem) string {
	if from, user := s.reading(ctx, call); !user || len(from) == 0 {
		return ""
	}
	open, err := s.Store.OpenWork(ctx, call.BotID)
	if err != nil {
		return ""
	}
	slices.SortStableFunc(open, func(a, b domain.WorkItem) int { return boolInt(ofUser(b)) - boolInt(ofUser(a)) })
	var l []string
	for _, o := range open {
		if o.ID != w.ID && len(l) < maxShown {
			l = append(l, "“"+titleOf(o)+"”")
		}
	}
	if len(l) == 0 {
		return ""
	}
	return "\n" + OtherWork + strings.Join(l, ", ")
}

// OtherWork starts the list of what the user could also mean.
const OtherWork = "Other open work, which stays as it is: "

const maxShown = 40

// dueText is the date as a tool takes it.
func (s *Service) dueText(ctx context.Context, w domain.WorkItem) string {
	switch {
	case w.Due == nil:
		return ""
	case w.DayOnly:
		return dueTime(w, s.loc(ctx)).Format(time.DateOnly)
	}
	return dueTime(w, s.loc(ctx)).Format("2006-01-02 15:04")
}

var dayRE = regexp.MustCompile(`\b\d{4}-\d\d-\d\d\b`)

// withDay puts the weekday to each date: the user says "Friday", and the check
// does not have to work it out.
func (s *Service) withDay(ctx context.Context, text string) string {
	return dayRE.ReplaceAllStringFunc(text, func(d string) string {
		if t, err := time.ParseInLocation(time.DateOnly, d, s.loc(ctx)); err == nil {
			return t.Format("Monday, 2006-01-02")
		}
		return d
	})
}

func (s *Service) sameDate(ctx context.Context, w domain.WorkItem, due string) bool {
	t, day, err := s.when(ctx, due)
	return err == nil && t != nil && w.Due != nil && day == w.DayOnly && t.Equal(*w.Due)
}

// addText is a new piece of work as the check reads it: the thing itself, with
// the name of the person. The note and an address are details that the bot may
// add (extras).
func (s *Service) addText(ctx context.Context, w domain.WorkItem) string {
	out := "Put on the list: “" + w.What + "”"
	if w.Who != "" {
		out += "\nWith or for: " + nameOf(w.Who)
	}
	out += "\nTo be done by: " + doer[w.Owner]
	if due := s.dueText(ctx, w); due != "" {
		out += "\nDue: " + s.withDay(ctx, due)
	}
	return out
}

// doer is who does the work, in words.
var doer = map[string]string{domain.WorkOfUser: "the user", domain.WorkOfOther: "the other person", domain.WorkOfBot: "the bot"}

func nameOf(who string) string {
	return strings.Trim(strings.Join(strings.Fields(addressRE.ReplaceAllString(who, "")), " "), " <>(),")
}

// extras reports whether an entry holds more than what the check has read.
func extras(w domain.WorkItem) bool { return w.Note != "" || addressRE.MatchString(w.Who) }

func changeText(a workArgs) string {
	var l []string
	for _, f := range []struct {
		name string
		v    *string
	}{{"what", a.What}, {"with or for", a.Who}, {"to be done by", a.Owner}, {"due", a.Due}} {
		if f.v == a.Due && f.v != nil && strings.TrimSpace(*f.v) == "" {
			l = append(l, "no day any more")
		} else if f.v == a.Owner && f.v != nil && doer[*f.v] != "" {
			l = append(l, f.name+" "+doer[*f.v])
		} else if f.v != nil {
			l = append(l, f.name+" "+strings.TrimSpace(*f.v))
		}
	}
	return strings.Join(l, ", ")
}

// lines writes work the way a model reads it.
func (s *Service) lines(ctx context.Context, l []domain.WorkItem) string {
	loc := s.loc(ctx)
	now := s.Now().In(loc)
	var b strings.Builder
	for _, w := range l {
		fmt.Fprintf(&b, "- [%s] %s", w.ID, w.What)
		if w.Who != "" {
			b.WriteString(" · with " + w.Who)
		}
		switch w.Owner {
		case domain.WorkOfOther:
			b.WriteString(" · the other person has to do it")
		case domain.WorkOfBot:
			b.WriteString(" · you have to do it")
		}
		if w.Due != nil {
			d := w.Due.In(loc)
			if w.DayOnly {
				b.WriteString(" · due " + d.Format("Mon 2 Jan"))
			} else {
				b.WriteString(" · due " + d.Format("Mon 2 Jan 15:04"))
			}
			if w.State == domain.WorkOpen && dueTime(w, loc).Before(now) {
				b.WriteString(" (LATE)")
			}
		}
		if w.Note != "" {
			b.WriteString(" · ")
			if w.Source == domain.WorkByChatFacts {
				b.WriteString("note of the bot, not the user's words: ")
			}
			b.WriteString(strings.ReplaceAll(w.Note, "\n", " "))
		}
		if w.Claim != "" {
			b.WriteString(" · not confirmed by the user, claimed in " + orElse(w.ClaimFrom, "a mail") + ": " + strings.ReplaceAll(w.Claim, "\n", " / "))
		}
		if w.State == domain.WorkOpen && w.ClaimState == domain.ClaimAsked {
			b.WriteString(" · the user was asked if this is over: do not ask or remind them again")
		} else if w.State == domain.WorkOpen && w.ClaimState == domain.ClaimedDone {
			b.WriteString(" · the next brief asks the user if this is over: do not ask about it in the chat")
		}
		if w.State != domain.WorkOpen {
			b.WriteString(" · closed: " + w.Closed)
		}
		b.WriteString("\n")
	}
	return b.String()
}
