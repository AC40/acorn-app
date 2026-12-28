package life

import (
	"time"
)

type Scripted struct {
	S    *Script
	Kind string
}

var ScriptedKinds = []string{"perfect", "forgetful", "old", "inventor", "hoarder"}

const dontKnow = "Das weiß ich leider nicht."

func (x Scripted) knows(told, now time.Time) bool {
	return x.Kind != "forgetful" || days(told, now) <= 60
}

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
