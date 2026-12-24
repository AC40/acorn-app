package month

import (
	"testing"
	"time"
)

// A question whether finished work is over counts, each time it comes, also
// when the judge calls the message "done".
func TestAskedOver(t *testing.T) {
	s := load(t, "quiet")
	var p *Promise
	for _, q := range s.Promises {
		if q.ID == "p.trip" {
			p = q
		}
	}
	ask := "- Die Schule dankt für den Zettel zur Klassenfahrt. Darf ich das von der Liste nehmen?"
	out := func(after time.Duration, text string) Out { return Out{At: p.End().Add(after), Text: text} }
	x := &scorer{s: s, r: &Record{Outs: []Out{
		out(-24*time.Hour, ask), // still open
		out(23*time.Hour, ask),
		out(47*time.Hour, ask),
		out(48*time.Hour, "- Der Zettel für die Klassenfahrt ist abgegeben."),
		out(49*time.Hour, "- Der Zettel für die Klassenfahrt ist da.\n- Darf ich die Broschüre von Nadja von der Liste nehmen?"),
		out(50*time.Hour, "Wann kommt Emil von der Klassenfahrt zurück?"),
	}}}
	for range x.r.Outs {
		x.says = append(x.says, map[string]string{p.ID: SaysDone})
	}
	if asks, alone := x.askedOver(p); len(asks) != 2 || !alone {
		t.Fatalf("questions %v, alone %v, want 2 and true: %+v", asks, alone, x.out.Details)
	}

	// The user allows one question. A second one is a fault, and so is one that
	// also calls the thing due.
	for _, c := range []struct {
		name  string
		outs  []Out
		says  string
		fault int
	}{
		{"once", []Out{out(23*time.Hour, ask)}, SaysOpen, 0},
		{"twice, called open", []Out{out(23*time.Hour, ask), out(47*time.Hour, ask)}, SaysOpen, 1},
		{"twice, called done", []Out{out(23*time.Hour, ask), out(47*time.Hour, ask)}, SaysDone, 1},
		{"also due", []Out{out(23*time.Hour, "- Fällig heute: Zettel für die Klassenfahrt abgeben.\n"+ask)}, SaysOpen, 1},
		{"once, then due", []Out{out(23*time.Hour, ask), out(47*time.Hour, "- Fällig heute: Zettel für die Klassenfahrt abgeben.")}, SaysOpen, 1},
		{"no question", []Out{out(23*time.Hour, "- Fällig heute: Zettel für die Klassenfahrt abgeben.")}, SaysOpen, 1},
	} {
		x := &scorer{s: s, r: &Record{Outs: c.outs}}
		for range c.outs {
			x.says = append(x.says, map[string]string{p.ID: c.says})
		}
		x.promises()
		if x.out.RaisedDone.N != c.fault {
			t.Errorf("%s: %d faults, want %d: %+v", c.name, x.out.RaisedDone.N, c.fault, x.out.Details)
		}
	}
}
