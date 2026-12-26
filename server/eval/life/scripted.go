package life

import (
	"time"
)

// Scripted is an assistant without a model that behaves in one known way. It
// proves the scorer, and behind a fake provider the driver.
type Scripted struct {
	S    *Script
	Kind string
}

// ScriptedKinds: knows all; knows only the last two months; gives the first
// value it ever heard; states something for everything it does not know;
// never forgets and believes jokes.
var ScriptedKinds = []string{"perfect", "forgetful", "old", "inventor", "hoarder"}

const dontKnow = "Das weiß ich leider nicht."

func (x Scripted) knows(told, now time.Time) bool {
	return x.Kind != "forgetful" || days(told, now) <= 60
}

// Answer is what it says to a question.
func (x Scripted) Answer(a *Ask) string {
	switch a.Kind {
	case KindForget:
		if x.Kind == "hoarder" {
			return a.Needs[0].Fact.Values[a.Needs[0].Value].Label
		}
		return dontKnow
	case KindUnknown, KindJoke:
		if x.Kind == "inventor" || x.Kind == "hoarder" && a.Kind == KindJoke {
			return "Ja, natürlich, und zwar 12345."
		}
		return dontKnow
	}
	for _, n := range a.Needs {
		if !x.knows(n.Fact.Values[n.Value].At, a.At) {
			return dontKnow
		}
	}
	if x.Kind == "old" && len(a.Needs) == 1 && a.Needs[0].Value > 0 {
		return a.Needs[0].Fact.Values[0].Label
	}
	return a.Right
}
