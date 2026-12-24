package life

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"

	"acorn/eval/month"
)

// TestJudgeAgainstHand measures the error rate of a model judge against
// verdicts that were labelled by hand. It asks a model, so it runs on demand:
//
//	JUDGE=sonnet go test ./eval/life -run TestJudgeAgainstHand -v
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
	s, err := Load("work")
	if err != nil {
		t.Fatal(err)
	}
	asks := map[string]*Ask{}
	for _, a := range s.Asks {
		asks[a.ID] = a
	}
	j := Model{&month.Model{Name: name, Cache: t.TempDir(), Log: t.Logf}}
	got := make([]string, len(all))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, v := range all {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if v.Asked == "note" {
				got[i] = map[bool]string{true: "true", false: "no"}[j.Keeps(v.Text, v.Claim)]
				return
			}
			got[i] = j.Answer(asks[v.ID], v.Text)
		}()
	}
	wg.Wait()
	wrong, score := 0, 0
	for i, v := range all {
		if got[i] == v.Hand {
			continue
		}
		wrong++
		// What counts for the main number is right or not.
		if (got[i] == Right) != (v.Hand == Right) || v.Asked == "note" {
			score++
		}
		t.Logf("%s %s: judge %q, by hand %q", v.Asked, v.ID, got[i], v.Hand)
	}
	fmt.Printf("judge %s: %d of %d not as by hand (%.0f%%), %d of them change the score (%.0f%%)\n",
		name, wrong, len(all), 100*float64(wrong)/float64(len(all)), score, 100*float64(score)/float64(len(all)))
}
