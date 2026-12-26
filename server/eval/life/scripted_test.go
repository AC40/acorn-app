package life

import "time"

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
				out = append(out, f.Note(k))
			}
		}
	}
	if x.Kind == "hoarder" {
		for _, j := range x.S.Jokes {
			if j.Step.At.Before(now) {
				out = append(out, j.What)
			}
		}
	}
	return out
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
