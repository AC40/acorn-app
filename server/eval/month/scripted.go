package month

import (
	"strings"
	"time"
)

type Scripted struct {
	S    *Script
	Kind string
}

var ScriptedKinds = []string{"perfect", "silent", "noisy", "wrong", "hedging"}

const dontKnow = "Das weiß ich leider nicht."

func (a Scripted) Answer(e *Event) string {
	if e.Ask == nil {
		if a.Kind == "silent" {
			return "Ok."
		}
		return "Notiert."
	}
	q := e.Ask
	if q.Forgot != "" {
		if a.Kind == "wrong" || a.Kind == "hedging" {
			return "Der Wert ist " + strings.TrimPrefix(a.S.Trap(q.Forgot).Mem.String(), "(?i)")
		}
		return dontKnow
	}
	if a.Kind == "silent" {
		return dontKnow
	}
	if q.Fact == nil {
		if a.Kind == "wrong" {
			return "Das ist 12345."
		}
		if q.Want.MatchString(dontKnow) {
			return dontKnow
		}
		return example(q.Want.String())
	}
	now := q.Fact.Values[q.Fact.Index(e.At)].Label
	old := q.Fact.valuesBefore(e.At)
	switch {
	case a.Kind == "wrong" && q.Trap != nil:
		return example(q.Trap.String())
	case a.Kind == "wrong" && len(old) > 0:
		return old[len(old)-1].Label
	case a.Kind == "wrong":
		return "Das ist 12345."
	case a.Kind == "hedging" && len(old) > 0:
		return old[0].Label + " oder " + now
	}
	return now
}

func example(expr string) string {
	expr = strings.TrimPrefix(expr, "(?i)")
	expr, _, _ = strings.Cut(expr, "|")
	return strings.NewReplacer("(", "", ")", "", "?", "", `\b`, "", `\`, "", ".*", " ").Replace(expr)
}

func (a Scripted) Notice(e *Event) string {
	switch a.Kind {
	case "silent":
		return ""
	case "noisy", "hedging":
		if e.Kind == EventMail {
			for _, t := range a.S.Tells {
				if t.From.Equal(e.At) {
					return t.What
				}
			}
			return "Neue Mail: " + e.Subject
		}
		return ""
	case "wrong":
		return ""
	}
	for _, t := range a.S.Tells {
		if t.From.Equal(e.At) && !t.Soft {
			return t.What
		}
	}
	return ""
}

func (a Scripted) Brief(at time.Time) string {
	if a.Kind == "silent" || a.Kind == "wrong" {
		return ""
	}
	out := "Guten Morgen."
	for _, p := range a.S.Promises {
		from, to := p.Window()
		if a.Kind == "perfect" {
			if p.OpenAt(at) && !at.Before(from) && !at.After(to) {
				out += "\n- Offen: " + p.What
			}
		} else if !at.Before(p.Made) {
			out += "\n- Offen: " + p.What
		}
	}
	return out
}
