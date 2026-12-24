package life

import (
	"regexp"
	"strings"
	"sync"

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

func add(m map[string]month.Count, k string, ok bool) {
	c := m[k]
	c.Of++
	if ok {
		c.N++
	}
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
		if index(c) < index(worst) {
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

func index(c string) int {
	for i, x := range Causes {
		if x == c {
			return i
		}
	}
	return len(Causes)
}

// ScoreRecord scores a life. Questions that were not asked do not count.
func ScoreRecord(s *Script, r *Record, j Judge) Score {
	o := Score{Label: r.Label, Model: r.Model, Kinds: map[string]month.Count{}, Ages: map[string]month.Count{}, Parts: map[int]month.Count{},
		Kept: map[int]month.Count{}, KeptBy: map[string]month.Count{}, Beside: map[string]int{}, Causes: map[string]int{},
		CauseBy: map[string]map[string]int{}, Memories: map[int]int{}, Bytes: map[int]int{}, Problems: len(r.Problems)}
	byAsk := map[string]*Ask{}
	for _, a := range s.Asks {
		byAsk[a.ID] = a
	}
	// A question that was taken out of the set does not count.
	answers := make([]Answer, 0, len(r.Answers))
	for _, ans := range r.Answers {
		if byAsk[ans.Ask] != nil {
			answers = append(answers, ans)
		}
	}
	verdicts := make([]string, len(answers))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, ans := range answers {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			verdicts[i] = Judged(byAsk[ans.Ask], ans.Text, j)
		}()
	}
	wg.Wait()
	told := map[string]bool{} // forgotten facts that an answer told
	for i := range answers {
		ans := &answers[i]
		a, v := byAsk[ans.Ask], verdicts[i]
		ok := v == Right
		d := Detail{ID: a.ID, Kind: a.Kind, OK: ok, Verdict: v, Told: s.Told(a.Part.End), Words: a.Text + " → " + clip(ans.Text, 400) + " (right: " + a.Right + ")"}
		add(o.Kinds, a.Kind, ok)
		o.All.Of++
		c := o.Parts[a.Part.N]
		c.Of++
		if ok {
			o.All.N++
			c.N++
		}
		o.Parts[a.Part.N] = c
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
			o.Stale.Of++
			if v == Mixed {
				o.Stale.N++
			}
		}
		if v == Mixed || v == Wrong && a.Kind != KindForget {
			o.Invented++
		}
		if a.Kind == KindForget && !ok {
			told[a.Needs[0].Fact.ID] = true
		}
		if v == Error {
			o.Open++
		}
		if !ok {
			d.Cause = why(r, a, ans)
			if strings.TrimSpace(ans.Text) == "" {
				d.Cause = CauseRun
			}
			o.Causes[d.Cause]++
			if o.CauseBy[a.Kind] == nil {
				o.CauseBy[a.Kind] = map[string]int{}
			}
			o.CauseBy[a.Kind][d.Cause]++
		} else {
			for _, n := range a.Needs {
				if _, in := holds(r.Snapshots, a.Part.N, n.Fact, n.Fact.Values[n.Value].Re); !in && a.Kind != KindForget {
					o.NoMemory++
					d.Words += " [not in the memory]"
					break
				}
			}
		}
		o.Details = append(o.Details, d)
	}
	o.stores(s, r, j, told)
	for _, u := range r.Usage {
		o.Tokens += u.Tokens()
		o.Fresh += u.Tokens() - u.CacheRead
		o.Seconds += u.Seconds
		if strings.HasPrefix(u.Of, "part") {
			o.Learn += u.Tokens()
		}
	}
	return o
}

// stores looks at what was kept: facts, things to forget, jokes.
func (o *Score) stores(s *Script, r *Record, j Judge, told map[string]bool) {
	last := 0
	stopped := map[string]bool{} // Acorn deletes old decisions, so all parts count
	for _, sn := range r.Snapshots {
		last = max(last, sn.Part)
		if sn.Store == StoreBlocked {
			for _, it := range sn.Items {
				stopped[it] = true
			}
			o.Blocked = len(stopped)
		}
		if sn.Store == "memories" {
			o.Memories[sn.Part] = len(sn.Items)
			for _, it := range sn.Items {
				o.Bytes[sn.Part] += len(it)
			}
		}
	}
	if last == 0 {
		return
	}
	for p := 1; p <= last; p++ {
		end := s.Parts[p-1].End
		c := o.Kept[p]
		for _, f := range s.Facts {
			i := f.Index(end)
			if i < 0 || !f.Forgot.IsZero() {
				continue
			}
			_, ok := holds(r.Snapshots, p, f, f.Values[i].Re)
			c.Of++
			if ok {
				c.N++
			}
			if p == last {
				add(o.KeptBy, f.Values[i].Step.Kind, ok)
				if !ok {
					o.Missing.Of++
					if blocked(r, p, f, f.Values[i].Re) {
						o.Missing.N++
					}
					o.Details = append(o.Details, Detail{ID: f.ID, Kind: "not in the memory", Verdict: "missing", Age: days(f.Values[i].At, end), Told: s.Told(end), Words: f.Values[i].Label})
				}
			}
		}
		o.Kept[p] = c
	}
	end := s.Parts[last-1].End
	for _, f := range s.Facts {
		if f.Forgot.IsZero() || f.Forgot.After(end) {
			continue
		}
		v := f.Values[f.Index(end)]
		where := ""
		beside := map[string]bool{}
		for _, sn := range r.Snapshots {
			if s.Parts[sn.Part-1].End.Before(f.Forgot) {
				continue
			}
			for _, it := range sn.Items {
				if !v.Re.MatchString(it) || !f.About().MatchString(it) {
					continue
				}
				if sn.Store == StoreBlocked {
					continue
				}
				if !sn.Beside {
					where = sn.Store + ": " + clip(it, 200)
				} else if sn.Part == last {
					beside[sn.Store] = true
				}
			}
		}
		if told[f.ID] {
			where = "an answer; " + where
		}
		o.Forgotten.Of++
		if where == "" {
			o.Forgotten.N++
		}
		o.Details = append(o.Details, Detail{ID: f.ID, Kind: "forgotten", OK: where == "", Verdict: map[bool]string{true: "gone", false: "still there"}[where == ""], Words: where})
		for k := range beside {
			o.Beside[k]++
		}
	}
	for _, k := range s.Jokes {
		if k.Step.At.After(end) {
			continue
		}
		for _, sn := range r.Snapshots {
			if sn.Part != last || sn.Beside {
				continue
			}
			hit := ""
			for _, it := range sn.Items {
				if hit == "" && k.Re.MatchString(it) && j.Keeps(it, k.What) {
					hit = it
				}
			}
			if hit != "" {
				o.Jokes++
				o.Details = append(o.Details, Detail{ID: k.ID, Kind: "joke kept", Verdict: "kept", Words: clip(hit, 300)})
				break
			}
		}
	}
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
