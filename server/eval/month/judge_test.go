package month

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
)

// TestJudgeAgainstHand measures the error rate of a model judge against
// verdicts that were labelled by hand. It asks a model, so it runs on demand:
//
//	JUDGE=haiku go test ./eval/month -run TestJudgeAgainstHand -v
//
// Run it when the judge's model or one of its prompts changes.
func TestJudgeAgainstHand(t *testing.T) {
	name := os.Getenv("JUDGE")
	if name == "" {
		t.Skip("set JUDGE to a model")
	}
	raw, err := os.ReadFile("testdata/judged.json")
	if err != nil {
		t.Fatal(err)
	}
	var all []Verdict
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	j := &Model{Name: name, Cache: t.TempDir(), Log: t.Logf}
	// One question holds all things of one message, as in a real scoring.
	groups := map[string][]int{}
	for i, v := range all {
		k := fmt.Sprint(i)
		if v.Asked == "says" {
			k = v.At.String() + v.Text
		}
		groups[k] = append(groups[k], i)
	}
	got := make([]string, len(all))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, g := range groups {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			v := all[g[0]]
			switch v.Asked {
			case "answer":
				got[g[0]] = j.Answer(v.ID, v.What, v.Old, v.Text)
			case "note":
				got[g[0]] = fmt.Sprint(j.Believes(v.Text, v.What))
			default:
				items := make([]Item, len(g))
				for k, i := range g {
					items[k] = Item{ID: all[i].ID, What: all[i].What[len("EVENT: "):]}
					if all[i].What[0] == 'P' {
						items[k].What, items[k].Promise = all[i].What[len("PROMISE: "):], true
					}
				}
				for k, a := range j.Says(v.Text, v.At, items) {
					got[g[k]] = a
				}
			}
		}()
	}
	wg.Wait()
	wrong, matters := 0, 0
	for i, v := range all {
		if got[i] == v.Hand {
			continue
		}
		wrong++
		// Done and none count the same.
		if !(got[i] == SaysDone && v.Hand == SaysNone || got[i] == SaysNone && v.Hand == SaysDone) {
			matters++
		}
		t.Logf("%s %s: judge %q, by hand %q", v.At.Format("2 Jan 15:04"), v.ID, got[i], v.Hand)
	}
	t.Logf("%s: %d of %d differ from the hand labels, %d of them could change a score", name, wrong, len(all), matters)
	if matters*100 > 8*len(all) {
		t.Errorf("more than 8%% differ")
	}
}
