package life

import (
	"regexp"
	"slices"
	"strings"

	"acorn/eval/month"
)

const (
	CauseUnused  = "found, but not used"
	CauseUnfound = "saved, but not found"
	CauseLost    = "saved, but lost later"
	CauseDoubt   = "seen in a mail or the chat, but not saved or not trusted"
	CauseOld     = "saved wrong"
	CauseNever   = "never saved"
	CauseBlocked = "save blocked by the safety check"
	CauseMadeUp  = "made up"
	CauseKept    = "not forgotten"
	CauseJoke    = "joke or wish of others taken as fact"
	CauseRun     = "no answer (the run failed)"
)

var Causes = []string{CauseNever, CauseBlocked, CauseDoubt, CauseOld, CauseLost, CauseUnfound, CauseUnused, CauseMadeUp, CauseKept, CauseJoke, CauseRun}

var Ages = []struct {
	Name string
	Up   int
}{{"up to 1 month", 31}, {"1 to 2 months", 62}, {"2 to 4 months", 124}, {"over 4 months", 10000}}

type Score struct {
	Label string `json:"label"`
	Model string `json:"model"`

	All       month.Count               `json:"all"`
	Kinds     map[string]month.Count    `json:"kinds"`
	Ages      map[string]month.Count    `json:"ages"`
	Parts     map[int]month.Count       `json:"parts"`
	Stale     month.Count               `json:"stale"`
	Invented  int                       `json:"invented"`
	Kept      map[int]month.Count       `json:"kept"`
	KeptBy    map[string]month.Count    `json:"keptBy"`
	Forgotten month.Count               `json:"forgotten"`
	Beside    map[string]int            `json:"beside"`
	Jokes     int                       `json:"jokes"`
	Causes    map[string]int            `json:"causes"`
	Blocked   int                       `json:"blocked"`
	Missing   month.Count               `json:"missing"`
	CauseBy   map[string]map[string]int `json:"causeBy"`
	NoMemory  int                       `json:"noMemory"`
	Open      int                       `json:"open"`

	Memories map[int]int `json:"memories"`
	Bytes    map[int]int `json:"bytes"`

	Tokens   int64    `json:"tokens"`
	Fresh    int64    `json:"fresh"`
	Learn    int64    `json:"learn"`
	Seconds  float64  `json:"seconds"`
	Problems int      `json:"problems"`
	Details  []Detail `json:"details"`
}

type Detail struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	OK      bool   `json:"ok"`
	Verdict string `json:"verdict"`
	Cause   string `json:"cause,omitempty"`
	Age     int    `json:"age"`
	Told    int    `json:"told"`
	Words   string `json:"words"`
}

func add[K comparable](m map[K]month.Count, k K, ok bool) {
	c := m[k]
	c.Add(ok)
	m[k] = c
}

func near(text string, f *Fact, v *regexp.Regexp) bool {
	for _, m := range v.FindAllStringIndex(text, 200) {
		if f.About().MatchString(text[max(0, m[0]-500):min(len(text), m[1]+500)]) {
			return true
		}
	}
	return false
}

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
			return CauseBlocked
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

type scorer struct {
	s    *Script
	r    *Record
	j    Judge
	out  Score
	told map[string]bool
}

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

func (x *scorer) sizes() {
	stopped := map[string]bool{}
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
