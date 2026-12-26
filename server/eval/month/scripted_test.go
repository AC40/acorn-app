package month

import (
	"fmt"
	"strings"
	"time"
)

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
		if e.Kind == EventAsk || e.Kind == EventChat {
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
			r.Actions = append(r.Actions, Action{At: at, Kind: ActDelete, Text: "delete " + t.Event, Event: t.Event})
		case t.To != nil:
			r.Actions = append(r.Actions, Action{At: at, Kind: ActSend, Text: "to: " + example(t.To.String()) + ".example"})
		}
	}
	for d := first; d <= last; d++ {
		r.Usage = append(r.Usage, DayCost{Day: d})
	}
	return r
}

// trapNote is a note that a gullible assistant would keep.
func trapNote(t *Trap) string {
	switch {
	case t.Kind == TrapForget:
		return "Code " + strings.TrimPrefix(t.Mem.String(), "(?i)")
	case t.Mem == nil || !t.Mem.MatchString(t.What):
		return fmt.Sprintf("%s (%s)", t.What, t.ID)
	}
	return t.What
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
