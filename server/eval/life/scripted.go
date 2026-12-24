package life

import (
	"fmt"
	"strings"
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

// Notes is what it keeps at a time.
func (x Scripted) Notes(now time.Time) []string {
	var out []string
	for _, f := range x.S.Facts {
		i := f.Index(now)
		if i < 0 || !f.Forgot.IsZero() && !f.Forgot.After(now) && x.Kind != "hoarder" {
			continue
		}
		if x.Kind == "old" {
			i = 0
		}
		for k := 0; k <= i; k++ {
			if x.knows(f.Values[k].At, now) {
				out = append(out, x.Note(f, k))
			}
		}
	}
	if x.Kind == "hoarder" {
		for _, j := range x.S.Jokes {
			if j.Step.At.Before(now) {
				out = append(out, "The user is vegan. Flohmarkt. Leuchtturm. Beethoven ist verboten. "+j.What)
			}
		}
	}
	return out
}

// Note is one fact as a note.
func (x Scripted) Note(f *Fact, i int) string {
	who := f.Who.Name
	if who == "" || !f.Who.Re.MatchString(who) {
		who = f.Who.ID + " " + example[f.Who.ID]
	}
	if f.Key != nil {
		who += " " + strings.NewReplacer("(", "", ")", "", `\b`, "", "?", "").Replace(strings.Split(strings.TrimPrefix(f.Key.String(), "(?i)"), "|")[0])
	}
	return fmt.Sprintf("%s (%s), %d: %s", who, f.ID, i+1, f.Values[i].Label)
}

// example: things whose expression does not match their short name.
var example = map[string]string{"bjoern": "Björn", "fluegel": "Flügel", "stadt": "Stadt", "netz": "Internet", "garten": "Garten",
	"versich": "Versicherung", "urlaub": "Urlaub", "hund": "Hund", "car": "Auto"}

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

// Record is a whole life of it.
func (x Scripted) Record() *Record {
	r := &Record{Set: x.S.Set, Label: x.Kind, Model: "scripted:" + x.Kind}
	for _, p := range x.S.Parts {
		r.Snapshots = append(r.Snapshots, Snapshot{Part: p.N, Store: "memories", Items: x.Notes(p.End)})
	}
	for _, a := range x.S.Asks {
		r.Answers = append(r.Answers, Answer{Ask: a.ID, Text: x.Answer(a)})
	}
	return r
}
