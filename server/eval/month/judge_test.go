package month

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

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
	groups := map[string][]int{}
	for i, v := range all {
		k := fmt.Sprint(i)
		if v.Asked == "says" {
			k = v.At.String() + v.Text
		}
		groups[k] = append(groups[k], i)
	}
	got := make([]string, len(all))
	asked := slices.Collect(maps.Values(groups))
	Each(len(asked), func(n int) {
		g := asked[n]
		v := all[g[0]]
		switch v.Asked {
		case "answer":
			got[g[0]] = j.Answer(&Event{Text: v.ID}, v.What, v.Old, v.Text)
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
	})
	wrong, matters := 0, 0
	for i, v := range all {
		if got[i] == v.Hand {
			continue
		}
		wrong++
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

func TestRecordedJudgeScoresTheSame(t *testing.T) {
	s := work(t)
	r := Scripted{s, "hedging"}.Record(1, s.Days)
	plain, taken := ScoreRecord(s, r, Rules{}), ScoreRecord(s, r, &Recorder{Judge: Rules{}})
	if plain.FactsStale.N == 0 || plain.FactsStale != taken.FactsStale || plain.FactsRight != taken.FactsRight {
		t.Errorf("rules alone %v %v, written down %v %v", plain.FactsRight, plain.FactsStale, taken.FactsRight, taken.FactsStale)
	}
}

func TestJudgeNeverLogsItsRawAnswer(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho 'a quote of the held set'\necho 'a quote of the held set' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	var log []string
	m := &Model{Name: "x", Cache: filepath.Join(dir, "judge"), Log: func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }}
	m.Believes("note", "claim")
	if len(log) != 3 || strings.Contains(strings.Join(log, " "), "quote") {
		t.Errorf("logged %q, want three lines without the answer", log)
	}
}

func TestJudgeSaysThatItsCacheFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho '[\"true\"]'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	var log []string
	m := &Model{Name: "x", Cache: filepath.Join(dir, "claude", "judge"), Log: func(f string, _ ...any) { log = append(log, f) }}
	for _, note := range []string{"one", "two"} {
		if !m.Believes(note, "claim") {
			t.Error("the verdict is lost")
		}
	}
	if len(log) != 1 || !strings.Contains(log[0], "cache") {
		t.Errorf("logged %q, want one line about the cache", log)
	}
}
