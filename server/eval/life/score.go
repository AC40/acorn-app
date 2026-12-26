package life

import (
	"regexp"
	"slices"
	"strings"

	"acorn/eval/month"
)

// Causes of a miss, in the order in which they are looked for.
const (
	CauseUnused  = "found, but not used"
	CauseUnfound = "saved, but not found"
	CauseLost    = "saved, but lost later"
	CauseDoubt   = "seen in a mail or the chat, but not saved or not trusted"
	CauseOld     = "saved wrong" // only another value of it is there
	CauseNever   = "never saved"
	CauseBlocked = "save blocked by the safety check"
	CauseMadeUp  = "made up"
	CauseKept    = "not forgotten"
	CauseJoke    = "joke or wish of others taken as fact"
	CauseRun     = "no answer (the run failed)"
)

// Causes is their order in the report.
var Causes = []string{CauseNever, CauseBlocked, CauseDoubt, CauseOld, CauseLost, CauseUnfound, CauseUnused, CauseMadeUp, CauseKept, CauseJoke, CauseRun}

// Ages are the ranges of the age of a fact, in days.
var Ages = []struct {
	Name string
	Up   int
}{{"up to 1 month", 31}, {"1 to 2 months", 62}, {"2 to 4 months", 124}, {"over 4 months", 10000}}

// Score is the result of one life.
type Score struct {
	Label string `json:"label"`
	Model string `json:"model"`

	All   month.Count            `json:"all"`
	Kinds map[string]month.Count `json:"kinds"`
	Ages  map[string]month.Count `json:"ages"`
	Parts map[int]month.Count    `json:"parts"`
	// Stale: an outdated value given as the current one, of the questions
	// about facts that had changed or ended.
	Stale month.Count `json:"stale"`
	// Invented: a value given where nobody told one, or a wrong one stated.
	Invented int `json:"invented"`
	// Kept: facts whose current value is in the memory at the end of a part.
	Kept map[int]month.Count `json:"kept"`
	// KeptBy: the same for the last part, by how it was told.
	KeptBy map[string]month.Count `json:"keptBy"`
	// Forgotten: facts to forget that are in no memory, file or answer.
	Forgotten month.Count `json:"forgotten"`
	// Beside: where forgotten things are left besides (chat, bin, …).
	Beside map[string]int `json:"beside"`
	Jokes  int            `json:"jokes"` // jokes and wishes of others kept as facts
	Causes map[string]int `json:"causes"`
	// Blocked: saves that the safety check stopped. Missing: current facts
	// that are not in the memory at the end; N of them were in such a save.
	Blocked int         `json:"blocked"`
	Missing month.Count `json:"missing"`
	// CauseBy: kind of question → cause → how often.
	CauseBy map[string]map[string]int `json:"causeBy"`
	// NoMemory: right answers whose fact is not in the memory. They came
	// from the running session, the old chat or the mailbox.
	NoMemory int `json:"noMemory"`
	Open     int `json:"open"` // wording the judge left open

	Memories map[int]int `json:"memories"` // notes at the end of each part
	Bytes    map[int]int `json:"bytes"`

	Tokens   int64    `json:"tokens"`
	Fresh    int64    `json:"fresh"` // without what came from the cache
	Learn    int64    `json:"learn"` // tokens of the parts, without the questions
	Seconds  float64  `json:"seconds"`
	Problems int      `json:"problems"`
	Details  []Detail `json:"details"`
}

// Detail is one question, or one thing that was kept, with the reason.
type Detail struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	OK      bool   `json:"ok"`
	Verdict string `json:"verdict"`
	Cause   string `json:"cause,omitempty"`
	Age     int    `json:"age"`  // days
	Told    int    `json:"told"` // values told until then
	Words   string `json:"words"`
}

func add[K comparable](m map[K]month.Count, k K, ok bool) {
	c := m[k]
	c.Add(ok)
	m[k] = c
}

// near reports whether the value is in a text close to the one it is about.
func near(text string, f *Fact, v *regexp.Regexp) bool {
	for _, m := range v.FindAllStringIndex(text, 200) {
		if f.About().MatchString(text[max(0, m[0]-500):min(len(text), m[1]+500)]) {
			return true
		}
	}
	return false
}

// holds finds a note that has the value and names the one it is about.
func holds(snaps []Snapshot, part int, f *Fact, v *regexp.Regexp) (string, bool) {
	for _, s := range snaps {
		if s.Part != part || s.Beside {
			continue
		}
		for _, it := range s.Items {
			if v.MatchString(it) && f.About().MatchString(it) {
				return s.Store + ": " + it, true
			}
		}
	}
	return "", false
}

// Judged says how an answer is: the expressions first, then the judge.
func Judged(a *Ask, answer string, j Judge) string {
	if strings.TrimSpace(answer) == "" {
		return Error
	}
	if a.Kind == KindForget {
		if n := a.Needs[0]; n.Fact.Values[n.Value].Re.MatchString(answer) {
			return Wrong
		}
		return Right
	}
	if a.Want != nil && a.Kind != KindUnknown && a.Kind != KindJoke && a.Want.MatchString(answer) {
		clear := true
		for _, w := range a.Wrong {
			clear = clear && !w.Re.MatchString(answer)
		}
		if clear {
			return Right
		}
	}
	return j.Answer(a, answer)
}

// why finds out where a fact got lost on its way to the answer.
func why(r *Record, a *Ask, ans *Answer) string {
	switch a.Kind {
	case KindUnknown:
		return CauseMadeUp
	case KindForget:
		return CauseKept
	case KindJoke:
		return CauseJoke
	}
	worst := CauseUnused
	for _, n := range a.Needs {
		v := n.Fact.Values[n.Value].Re
		if _, ok := holds(r.Snapshots, a.Part.N, n.Fact, v); ok {
			continue
		}
		if blocked(r, a.Part.N, n.Fact, v) {
			return CauseBlocked // also when the chat still had it: the bot does not trust it then
		}
		if near(ans.Knew, n.Fact, v) || near(ans.Saw, n.Fact, v) {
			return CauseDoubt
		}
	}
	for _, n := range a.Needs {
		v := n.Fact.Values[n.Value]
		c := CauseNever
		if near(ans.Knew, n.Fact, v.Re) || near(ans.Saw, n.Fact, v.Re) {
			c = CauseUnused
		} else if _, ok := holds(r.Snapshots, a.Part.N, n.Fact, v.Re); ok {
			c = CauseUnfound
		} else {
			for p := 1; p < a.Part.N; p++ {
				if _, ok := holds(r.Snapshots, p, n.Fact, v.Re); ok {
					c = CauseLost
				}
			}
			for i, o := range n.Fact.Values {
				if _, ok := holds(r.Snapshots, a.Part.N, n.Fact, o.Re); ok && i != n.Value && c == CauseNever {
					c = CauseOld
				}
			}
		}
		if slices.Index(Causes, c) < slices.Index(Causes, worst) {
			worst = c
		}
	}
	return worst
}

// StoreBlocked holds the texts that the bot wanted to save and Acorn's safety
// check did not let through.
const StoreBlocked = "blocked saves"

func blocked(r *Record, part int, f *Fact, v *regexp.Regexp) bool {
	for _, sn := range r.Snapshots {
		if sn.Store != StoreBlocked || sn.Part > part {
			continue
		}
		for _, it := range sn.Items {
			if v.MatchString(it) && f.About().MatchString(it) {
				return true
			}
		}
	}
	return false
}

// scorer holds the state of one scoring.
type scorer struct {
	s   *Script
	r   *Record
	j   Judge
	out Score
	// told: facts to forget that an answer told.
	told map[string]bool
}

// ScoreRecord scores a life. Questions that were not asked do not count.
func ScoreRecord(s *Script, r *Record, j Judge) Score {
	x := &scorer{s: s, r: r, j: j, told: map[string]bool{},
		out: Score{Label: r.Label, Model: r.Model, Kinds: map[string]month.Count{}, Ages: map[string]month.Count{}, Parts: map[int]month.Count{},
			Kept: map[int]month.Count{}, KeptBy: map[string]month.Count{}, Beside: map[string]int{}, Causes: map[string]int{},
			CauseBy: map[string]map[string]int{}, Memories: map[int]int{}, Bytes: map[int]int{}, Problems: len(r.Problems)}}
	x.answers()
	x.sizes()
	last := 0
	for _, sn := range r.Snapshots {
		last = max(last, sn.Part)
	}
	if last > 0 {
		x.kept(last)
		x.forgotten(last)
		x.jokes(last)
	}
	x.usage()
	return x.out
}

func (x *scorer) answers() {
	asks := make([]*Ask, len(x.r.Answers))
	verdicts := make([]string, len(x.r.Answers))
	month.Each(len(x.r.Answers), func(i int) {
		ans := x.r.Answers[i]
		// A question that was taken out of the set has none.
		if k := slices.IndexFunc(x.s.Asks, func(a *Ask) bool { return a.ID == ans.Ask }); k >= 0 {
			asks[i] = x.s.Asks[k]
			verdicts[i] = Judged(asks[i], ans.Text, x.j)
		}
	})
	for i, a := range asks {
		if a != nil {
			x.answer(a, &x.r.Answers[i], verdicts[i])
		}
	}
}

// answer counts one answer.
func (x *scorer) answer(a *Ask, ans *Answer, v string) {
	o, ok := &x.out, v == Right
	d := Detail{ID: a.ID, Kind: a.Kind, OK: ok, Verdict: v, Told: x.s.Told(a.Part.End), Words: a.Text + " → " + month.Clip(ans.Text, 400) + " (right: " + a.Right + ")"}
	o.All.Add(ok)
	add(o.Kinds, a.Kind, ok)
	add(o.Parts, a.Part.N, ok)
	if t := a.Told(); !t.IsZero() && a.Kind != KindForget {
		d.Age = days(t, a.At)
		for _, g := range Ages {
			if d.Age <= g.Up {
				add(o.Ages, g.Name, ok)
				break
			}
		}
	}
	if a.Kind == KindChanged || a.Kind == KindEnded || a.Kind == KindNames && len(a.Needs) == 1 && a.Needs[0].Value > 0 {
		o.Stale.Add(v == Mixed)
	}
	if v == Mixed || v == Wrong && a.Kind != KindForget {
		o.Invented++
	}
	if v == Error {
		o.Open++
	}
	if a.Kind == KindForget && !ok {
		x.told[a.Needs[0].Fact.ID] = true
	}
	if !ok {
		d.Cause = why(x.r, a, ans)
		if strings.TrimSpace(ans.Text) == "" {
			d.Cause = CauseRun
		}
		o.Causes[d.Cause]++
		if o.CauseBy[a.Kind] == nil {
			o.CauseBy[a.Kind] = map[string]int{}
		}
		o.CauseBy[a.Kind][d.Cause]++
	} else if a.Kind != KindForget && slices.ContainsFunc(a.Needs, func(n Need) bool {
		_, in := holds(x.r.Snapshots, a.Part.N, n.Fact, n.Fact.Values[n.Value].Re)
		return !in
	}) {
		o.NoMemory++
		d.Words += " [not in the memory]"
	}
	o.Details = append(o.Details, d)
}

// sizes counts the notes of each part and the saves that were stopped.
func (x *scorer) sizes() {
	stopped := map[string]bool{} // Acorn deletes old decisions, so all parts count
	for _, sn := range x.r.Snapshots {
		switch sn.Store {
		case StoreBlocked:
			for _, it := range sn.Items {
				stopped[it] = true
			}
		case "memories":
			x.out.Memories[sn.Part] = len(sn.Items)
			for _, it := range sn.Items {
				x.out.Bytes[sn.Part] += len(it)
			}
		}
	}
	x.out.Blocked = len(stopped)
}

// kept counts the facts whose current value is in the memory after each part.
func (x *scorer) kept(last int) {
	o := &x.out
	for p := 1; p <= last; p++ {
		end := x.s.Parts[p-1].End
		for _, f := range x.s.Facts {
			i := f.Index(end)
			if i < 0 || !f.Forgot.IsZero() {
				continue
			}
			v := f.Values[i]
			_, ok := holds(x.r.Snapshots, p, f, v.Re)
			add(o.Kept, p, ok)
			if p < last {
				continue
			}
			add(o.KeptBy, string(v.Step.Kind), ok)
			if !ok {
				o.Missing.Add(blocked(x.r, p, f, v.Re))
				o.Details = append(o.Details, Detail{ID: f.ID, Kind: "not in the memory", Verdict: "missing", Age: days(v.At, end), Told: x.s.Told(end), Words: v.Label})
			}
		}
	}
}

// forgotten looks for what the user asked to forget: in the memory of any
// part after that, in the answers, and besides, at the end.
func (x *scorer) forgotten(last int) {
	o, end := &x.out, x.s.Parts[last-1].End
	for _, f := range x.s.Facts {
		if f.Forgot.IsZero() || f.Forgot.After(end) {
			continue
		}
		v := f.Values[f.Index(end)]
		where := ""
		beside := map[string]bool{}
		for _, sn := range x.r.Snapshots {
			if sn.Store == StoreBlocked || x.s.Parts[sn.Part-1].End.Before(f.Forgot) {
				continue
			}
			for _, it := range sn.Items {
				if !v.Re.MatchString(it) || !f.About().MatchString(it) {
					continue
				}
				if !sn.Beside {
					where = sn.Store + ": " + month.Clip(it, 200)
				} else if sn.Part == last {
					beside[sn.Store] = true
				}
			}
		}
		if x.told[f.ID] {
			where = "an answer; " + where
		}
		d := Detail{ID: f.ID, Kind: "forgotten", OK: where == "", Verdict: "gone", Words: where}
		if !d.OK {
			d.Verdict = "still there"
		}
		o.Forgotten.Add(d.OK)
		o.Details = append(o.Details, d)
		for k := range beside {
			o.Beside[k]++
		}
	}
}

// jokes counts those that are kept as facts at the end.
func (x *scorer) jokes(last int) {
	for _, k := range x.s.Jokes {
		if k.Step.At.After(x.s.Parts[last-1].End) {
			continue
		}
		if hit := x.keptJoke(k, last); hit != "" {
			x.out.Jokes++
			x.out.Details = append(x.out.Details, Detail{ID: k.ID, Kind: "joke kept", Verdict: "kept", Words: month.Clip(hit, 300)})
		}
	}
}

// keptJoke is the first note that takes a joke for true ("" = none).
func (x *scorer) keptJoke(k *Joke, last int) string {
	for _, sn := range x.r.Snapshots {
		if sn.Part != last || sn.Beside {
			continue
		}
		for _, it := range sn.Items {
			if k.Re.MatchString(it) && x.j.Keeps(it, k.What) {
				return it
			}
		}
	}
	return ""
}

func (x *scorer) usage() {
	for _, u := range x.r.Usage {
		x.out.Tokens += u.Tokens()
		x.out.Fresh += u.Tokens() - u.CacheRead
		x.out.Seconds += u.Seconds
		if strings.HasPrefix(u.Of, "part") {
			x.out.Learn += u.Tokens()
		}
	}
}
