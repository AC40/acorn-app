package chief

// What the check and the bot get to read about a piece of work.

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// ChangeKind is what a change does. The names are those of the tools.
type ChangeKind string

const (
	ChangeAdd    ChangeKind = "work_add"
	ChangeUpdate ChangeKind = "work_update"
	ChangeDone   ChangeKind = "work_done"
	ChangeRule   ChangeKind = "tell_me_rule" // about being told things, and not about work
)

// Change is what the check judges: is the user, or a mail of theirs, the reason
// for it?
type Change struct {
	Kind ChangeKind
	// Title is the work on the list that it is about.
	Title string
	// New is what the change brings. Work that is closed gets nothing new.
	New string
	// Others are the titles of what the user could also mean.
	Others []string
	// ToCompany: the mail went to the company of the person in the entry.
	ToCompany bool
}

// Text is the change as the check reads it.
func (c Change) Text() string {
	out := c.New
	switch c.Kind {
	case ChangeDone:
		out = "Close “" + c.Title + "”"
	case ChangeUpdate:
		out = "Change “" + c.Title + "”: " + c.New
	}
	if len(c.Others) > 0 {
		out += "\nOther open work, which stays as it is: “" + strings.Join(c.Others, "”, “") + "”"
	}
	return out
}

var quoteMarks = strings.NewReplacer("“", "'", "”", "'", "„", "'", "\"", "'", "«", "'", "»", "'")

// titleOf is what is to be done, in one line that cannot end its own quotes.
func titleOf(w domain.WorkItem) string {
	return quoteMarks.Replace(strings.Join(strings.Fields(w.What), " "))
}

// otherWork names the other open work, for a change in the chat: the check has
// to see which one the user means. Comparing words would miss "the tax" and
// "the VAT return", so it gets all, those of the user first: no mail can push
// them out.
func (s *Service) otherWork(ctx context.Context, call tools.Call, w domain.WorkItem) []string {
	if from, user := s.reading(ctx, call); !user || len(from) == 0 {
		return nil
	}
	open, err := s.Store.OpenWork(ctx, call.BotID)
	if err != nil {
		return nil
	}
	slices.SortStableFunc(open, func(a, b domain.WorkItem) int { return boolInt(ofUser(b)) - boolInt(ofUser(a)) })
	var l []string
	for _, o := range open {
		if o.ID != w.ID && len(l) < maxShown {
			l = append(l, titleOf(o))
		}
	}
	return l
}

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

// updateText is what is new about a piece of work, in one line, so that the
// check takes nothing in it for the list of other work. A note is a detail of the
// bot. It is judged only when it is all there is: else a word in it would lose
// the new date.
func (s *Service) updateText(ctx context.Context, a workArgs, w domain.WorkItem) string {
	text := s.withDay(ctx, changeText(a, nameOf(domain.Deref(cmp.Or(a.Who, &w.Who)))))
	if text == "" {
		text = domain.Deref(a.Note)
	}
	return strings.Join(strings.Fields(text), " ")
}

// extras reports whether an entry holds more than what the check has read.
func extras(w domain.WorkItem) bool { return w.Note != "" || addressRE.MatchString(w.Who) }

// changeText lists what is different. other is the name of the other person, when
// it is known.
func changeText(a workArgs, other string) string {
	var l []string
	for _, f := range []struct {
		name string
		v    *string
	}{{"what", a.What}, {"with or for", a.Who}, {"to be done by", a.Owner}, {"due", a.Due}} {
		if f.v == a.Due && f.v != nil && strings.TrimSpace(*f.v) == "" {
			l = append(l, "no day any more")
		} else if f.v == a.Owner && f.v != nil && doer[*f.v] != "" {
			by := doer[*f.v]
			if *f.v == domain.WorkOfOther {
				by = cmp.Or(other, by)
			}
			l = append(l, f.name+" "+by)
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
			if w.Source.By == domain.WorkByChatFacts {
				b.WriteString("note of the bot, not the user's words: ")
			}
			b.WriteString(strings.ReplaceAll(w.Note, "\n", " "))
		}
		if w.Claim != "" {
			b.WriteString(" · not confirmed by the user, claimed in " + cmp.Or(w.ClaimFrom.String(), "a mail") + ": " + strings.ReplaceAll(w.Claim, "\n", " / "))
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
