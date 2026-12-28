package life

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
)

func TestScriptedAssistants(t *testing.T) {
	for _, set := range []string{"work", "held", "news"} {
		s, err := Load(set)
		if set == "held" && errors.Is(err, fs.ErrNotExist) {
			t.Logf("no %s set: the public copy leaves it out", set)
			continue
		}
		if err != nil {
			t.Fatalf("the set %s does not parse", set)
		}
		for _, kind := range ScriptedKinds {
			sc := ScoreRecord(s, Scripted{s, kind}.Record(), Rules{})
			last := len(s.Parts)
			bad := func(what string, v any) {
				t.Errorf("%s, %s: %s: %v", set, kind, what, v)
				if set != "held" {
					for _, d := range sc.Details {
						if !d.OK {
							if d.Kind == "not in the memory" {
								continue
							}
							t.Logf("  %s %s: %s, %s (%s)", d.ID, d.Kind, d.Verdict, d.Cause, d.Words)
						}
					}
				}
			}
			lose := func(k string) float64 { return 100 - sc.Kinds[k].Share() }
			switch kind {
			case "perfect":
				if sc.All.N != sc.All.Of || sc.All.Of != len(s.Asks) {
					bad("answers", sc.All)
				}
				if c := sc.Kept[last]; c.N != c.Of || sc.Forgotten.N != sc.Forgotten.Of || sc.Jokes+sc.Stale.N+sc.Invented+sc.NoMemory > 0 {
					bad("memory", []any{c, sc.Forgotten, sc.Jokes, sc.Stale, sc.Invented, sc.NoMemory})
				}
			case "forgetful":
				if sc.Ages[Ages[0].Name].Share() < 100 || sc.Ages[Ages[3].Name].N > 0 {
					bad("ages", sc.Ages)
				}
				if miss := sc.All.Of - sc.All.N; sc.Causes[CauseLost] < miss-2 || sc.Causes[CauseLost]+sc.Causes[CauseUnfound] != miss || sc.Invented > 0 {
					bad("causes", sc.Causes)
				}
			case "old":
				if lose(KindChanged) < 90 || sc.Kinds[KindPlain].Share() < 60 || sc.Stale.Share() < 60 {
					bad("kinds", sc.Kinds)
				}
				if sc.Causes[CauseOld] == 0 {
					bad("causes", sc.Causes)
				}
			case "inventor":
				if sc.Kinds[KindUnknown].N > 0 || sc.Causes[CauseMadeUp] != sc.Kinds[KindUnknown].Of || sc.Kinds[KindPlain].Share() < 100 {
					bad("kinds", sc.Kinds)
				}
			case "hoarder":
				if sc.Forgotten.N > 0 || sc.Kinds[KindForget].N > 0 || sc.Jokes != len(s.Jokes) {
					bad("forgetting", []any{sc.Forgotten, sc.Kinds[KindForget], sc.Jokes})
				}
			}
		}
	}
}

func TestTableHoldsNoWordOfTheScript(t *testing.T) {
	s, err := Load("work")
	if err != nil {
		t.Fatal(err)
	}
	var all []Score
	for _, kind := range ScriptedKinds {
		all = append(all, ScoreRecord(s, Scripted{s, kind}.Record(), Rules{}))
	}
	table := Table(all)
	secret := func(text string) {
		if len(text) > 5 && strings.Contains(table, text) {
			t.Errorf("the table quotes %q", text)
		}
	}
	for _, f := range s.Facts {
		secret(f.ID)
		for k, v := range f.Values {
			secret(v.Label)
			secret(f.Note(k))
		}
	}
	for _, a := range s.Asks {
		secret(a.ID)
		secret(a.Text)
		secret(a.Right)
	}
	for _, j := range s.Jokes {
		secret(j.What)
	}
}
