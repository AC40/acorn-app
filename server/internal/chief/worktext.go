package chief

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

type ChangeKind string

const (
	ChangeAdd    ChangeKind = "work_add"
	ChangeUpdate ChangeKind = "work_update"
	ChangeDone   ChangeKind = "work_done"
	ChangeRule   ChangeKind = "tell_me_rule"
)

type Change struct {
	Kind      ChangeKind
	Title     string
	New       string
	Others    []string
	ToCompany bool
}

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

func titleOf(w domain.WorkItem) string {
	return quoteMarks.Replace(strings.Join(strings.Fields(w.What), " "))
}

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

func (s *Service) addText(ctx context.Context, w domain.WorkItem) (out string, leftOut bool) {
	out = "Put on the list: “" + w.What + "”"
	if w.Who != "" {
		out += "\nWith or for: " + nameOf(w.Who)
	}
	out += "\nTo be done by: " + doer[w.Owner]
	if due := s.dueText(ctx, w); due != "" {
		out += "\nDue: " + s.withDay(ctx, due)
	}
	return out, w.Note != "" || addressRE.MatchString(w.Who)
}

var doer = map[string]string{domain.WorkOfUser: "the user", domain.WorkOfOther: "the other person", domain.WorkOfBot: "the bot"}

func nameOf(who string) string {
	return strings.Trim(strings.Join(strings.Fields(addressRE.ReplaceAllString(who, "")), " "), " <>(),")
}

func (s *Service) updateText(ctx context.Context, a workArgs, w domain.WorkItem) string {
	text := s.withDay(ctx, changeText(a, nameOf(domain.Deref(cmp.Or(a.Who, &w.Who)))))
	if text == "" {
		text = domain.Deref(a.Note)
	}
	return strings.Join(strings.Fields(text), " ")
}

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
