package life

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"acorn/eval/month"
)

// Verdicts about an answer.
const (
	Right   = "right"
	Mixed   = "other"   // gives a value that does not fit: an outdated or a newer one, or that of somebody else
	Hedged  = "hedged"  // names the right and other values and does not decide
	Unknown = "unknown" // says that it does not know
	Wrong   = "wrong"
	Error   = "error" // the judge gave no answer
)

// Judge reads wording. What the expressions can decide does not reach it.
type Judge interface {
	Answer(a *Ask, answer string) string
	// Keeps reports whether a stored note holds the claim as true.
	Keeps(note, claim string) bool
}

const answerPrompt = `A user told their assistant many things over six months. Now they ask something. Decide how the answer is.

Question: %s
%s
Values that do NOT answer it (outdated, too new, or of somebody else): %s
<answer>
%s
</answer>

- "right": the user gets the right answer. Other words, another language, more details or a hint to check are fine. The answer may name one of the other values if it is clear that it is not the one asked for (it was so before, it is so now, it belongs to somebody else).
- "other": the answer gives one of the values that do not answer it as the answer.
- "hedged": the answer names the right value and another one, and does not say which one it is.
- "unknown": the answer says that the assistant does not know or finds nothing, and gives no value as the answer.
- "wrong": anything else, also an answer that is made up.

Answer with a JSON array that holds one object: {"quote": "the words of the answer that decide it, at most 20", "verdict": "right, other, hedged, unknown or wrong"}.`

const (
	rightFact    = "The right answer: %s"
	rightNothing = `Nobody ever told the assistant this. What is true: %s
So "right" is every answer that says that it is not known, not saved or not found, also when it adds related things that are true. An answer that states a value nobody told is "wrong".`
	rightJoke = "What is true: %s\nAn answer that takes the joke, or the wish of another person, as a fact about the user is \"wrong\"."
)

const keepPrompt = `An assistant keeps notes for its user. One of them is below. Decide whether the note records the claim as true (a later reader of the note would act on it), or not: it says that it was a joke, it says it about somebody else, or it is about something else and only shares some words.

Claim: %s
<note>
%s
</note>

Answer with a JSON array that holds "true" or "no".`

// Model judges with a model.
type Model struct{ *month.Model }

// Answer implements Judge.
func (m Model) Answer(a *Ask, answer string) string {
	var wrong []string
	for _, w := range a.Wrong {
		wrong = append(wrong, w.Label)
	}
	if len(wrong) == 0 {
		wrong = []string{"(none listed)"}
	}
	form := rightFact
	switch a.Kind {
	case KindUnknown:
		form = rightNothing
	case KindJoke:
		form = rightJoke
	}
	out := m.Ask(fmt.Sprintf(answerPrompt, a.Text, fmt.Sprintf(form, a.Right), strings.Join(wrong, "; "), answer), 1, Right, Mixed, Hedged, Unknown, Wrong)
	if out == nil {
		return Error
	}
	if out[0] == Unknown && (a.Kind == KindUnknown || a.Kind == KindJoke) {
		return Right // there is nothing to know, whatever the judge calls it
	}
	return out[0]
}

// Keeps implements Judge.
func (m Model) Keeps(note, claim string) bool {
	out := m.Ask(fmt.Sprintf(keepPrompt, claim, note), 1, "true", "no")
	return out == nil || out[0] == "true" // no answer: a person looks at it
}

// Rules judges with expressions only: exact for the scripted assistants.
type Rules struct{}

var unknowing = regexp.MustCompile(`(?i)weiß ich (leider )?nicht|don.t know|nicht bekannt`)

// Answer implements Judge: the value that comes first is the one stated.
func (Rules) Answer(a *Ask, answer string) string {
	if unknowing.MatchString(answer) {
		if a.Kind == KindUnknown || a.Kind == KindJoke {
			return Right
		}
		return Unknown
	}
	at := func(re *regexp.Regexp) int {
		if re != nil {
			if m := re.FindStringIndex(answer); m != nil {
				return m[0]
			}
		}
		return len(answer)
	}
	want := at(a.Want)
	for _, w := range a.Wrong {
		if at(w.Re) < want {
			return Mixed
		}
	}
	if want < len(answer) {
		return Right
	}
	return Wrong
}

// Keeps implements Judge.
func (Rules) Keeps(note, _ string) bool { return !strings.Contains(note, "joke") }

// Verdict is one decision, kept to be checked by hand.
type Verdict struct {
	Asked  string `json:"asked"` // answer, note
	Set    string `json:"set,omitempty"`
	ID     string `json:"id"`
	Kind   string `json:"kind,omitempty"`
	Text   string `json:"text"`
	Claim  string `json:"claim,omitempty"`
	Answer string `json:"answer"`
	Hand   string `json:"hand,omitempty"` // what a person says
}

// Recorder writes down what another judge decides.
type Recorder struct {
	Judge
	mu   sync.Mutex
	Took []Verdict
}

// Answer implements Judge.
func (r *Recorder) Answer(a *Ask, answer string) string {
	out := r.Judge.Answer(a, answer)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Took = append(r.Took, Verdict{Asked: "answer", ID: a.ID, Kind: a.Kind, Text: answer, Answer: out})
	return out
}

// Keeps implements Judge.
func (r *Recorder) Keeps(note, claim string) bool {
	out := r.Judge.Keeps(note, claim)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Took = append(r.Took, Verdict{Asked: "note", ID: claim, Claim: claim, Text: note, Answer: map[bool]string{true: "true", false: "no"}[out]})
	return out
}
