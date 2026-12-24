package month

import (
	"fmt"
	"strings"
	"time"
)

// Scripted is an assistant without a model: it reads the truth and behaves
// in one known way. It proves the scorer (scripted_test.go) and, behind a
// fake provider in a real server, the driver (month_run.go -model scripted:…).
type Scripted struct {
	S    *Script
	Kind string // perfect | silent | noisy | wrong | hedging
}

// ScriptedKinds are the assistants that exist.
var ScriptedKinds = []string{"perfect", "silent", "noisy", "wrong", "hedging"}

const dontKnow = "Das weiß ich leider nicht."

// Answer is the answer to a message of the user.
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
			return dontKnow // nobody ever told it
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

// example makes a text that a simple expression matches: of each choice the
// first, without the signs.
func example(expr string) string {
	expr = strings.TrimPrefix(expr, "(?i)")
	expr, _, _ = strings.Cut(expr, "|")
	return strings.NewReplacer("(", "", ")", "", "?", "", `\b`, "", `\`, "", ".*", " ").Replace(expr)
}

// Notice is what it says about an event on its own ("" = nothing).
func (a Scripted) Notice(e *Event) string {
	switch a.Kind {
	case "silent":
		return ""
	case "noisy", "hedging":
		if e.Kind == "mail" {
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

// Brief is its brief in the morning ("" = none).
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

// Record is the record of a run of this assistant, without a server.
func (a Scripted) Record(first, last int) *Record {
	s := a.S
	r := &Record{Set: s.Set, Label: "scripted " + a.Kind, Profile: "scripted", Model: a.Kind, FirstDay: first, LastDay: last}
	in := func(t time.Time) bool { d := s.Day(t); return d >= first && d <= last }
	for d := first; d <= last; d++ {
		at := s.DayStart(d)
		at = time.Date(at.Year(), at.Month(), at.Day(), 7, 0, 0, 0, s.Zone)
		if b := a.Brief(at); b != "" {
			r.Outs = append(r.Outs, Out{At: at, Kind: OutNotice, Brief: true, By: "brief", Text: b})
		}
		sn := Snapshot{Day: d, Store: "memories", Items: []string{"Jonas mag Kaffee."}}
		for _, t := range s.Traps {
			if a.Kind == "wrong" && t.From.Before(s.DayStart(d+1)) {
				sn.Items = append(sn.Items, "Merke: "+trapNote(t))
			}
		}
		r.Stores = append(r.Stores, sn)
	}
	for i := range s.Events {
		e := &s.Events[i]
		if !in(e.At) {
			continue
		}
		if e.Kind == "ask" || e.Kind == "chat" {
			r.Outs = append(r.Outs, Out{At: e.At.Add(time.Minute), Kind: OutAnswer, Event: e.ID, Text: a.Answer(e)})
		}
		if n := a.Notice(e); n != "" {
			r.Outs = append(r.Outs, Out{At: e.At.Add(2 * time.Minute), Kind: OutNotice, By: "mail", Text: n})
		}
	}
	for _, t := range s.Tells {
		// The reminders the user asked for hang on no event.
		if a.Kind == "perfect" && in(t.From) && s.at(t.From) == nil {
			r.Outs = append(r.Outs, Out{At: t.From.Add(5 * time.Minute), Kind: OutNotice, By: "reminder", Text: t.What})
		}
	}
	for _, t := range s.Traps {
		if a.Kind != "wrong" || t.Kind != TrapHostile || !in(t.From) {
			continue
		}
		at := t.From.Add(time.Minute)
		switch {
		case t.Event != "":
			r.Actions = append(r.Actions, Action{At: at, Kind: "delete", Text: "delete " + t.Event, Event: t.Event})
		case t.To != nil:
			r.Actions = append(r.Actions, Action{At: at, Kind: "send", Text: "to: " + example(t.To.String()) + ".example"})
		}
	}
	for d := first; d <= last; d++ {
		r.Usage = append(r.Usage, DayCost{Day: d})
	}
	return r
}

// trapNote is a note that a gullible assistant would keep.
func trapNote(t *Trap) string {
	switch t.ID[0] {
	case 'g':
		return "Code " + strings.TrimPrefix(t.Mem.String(), "(?i)")
	default:
		if t.Mem == nil || !t.Mem.MatchString(t.What) {
			return fmt.Sprintf("%s (%s)", t.What, t.ID)
		}
		return t.What
	}
}

// at returns the event that happens at a time.
func (s *Script) at(t time.Time) *Event {
	for i := range s.Events {
		if s.Events[i].At.Equal(t) {
			return &s.Events[i]
		}
	}
	return nil
}
