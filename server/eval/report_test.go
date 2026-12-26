package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func res(task, brain string, pass bool) Result {
	return Result{Task: task, Area: areaOrder[0], Brain: brain, Pass: pass, Checks: []Check{{Name: "the check", OK: pass}}}
}

func TestSummaryCountsByAreaAndBrain(t *testing.T) {
	bad := res("two", "api", false)
	bad.Flags = []string{"error item: no"}
	got := summaryText([]Result{res("one", "claude", true), res("two", "claude", true), res("one", "api", true), bad})
	for _, want := range []string{
		"| Area | api | claude |",
		"| " + areaOrder[0] + " | 1/2 | 2/2 |",
		"| **all** | **1/2** | **2/2** |",
		"- two on api: the check",
		"- two on api: error item: no",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("no line %q in\n%s", want, got)
		}
	}
	if got := summaryText([]Result{res("one", "claude", true)}); !strings.Contains(got, "Failed:\n- none\n") || strings.Contains(got, "Flags") {
		t.Errorf("a clean run:\n%s", got)
	}
}

// A brain that only one of the two runs had is still shown, and a task that
// left the suite is not in the sum.
func TestComparisonShowsTheBrainsOfBothSides(t *testing.T) {
	one, two := Tasks[0].ID, Tasks[1].ID
	got := compareText(
		[]Result{res(one, "old", true), res(one, "both", false), res("gone", "both", true)},
		[]Result{res(one, "both", true), res(two, "both", true), res(two, "both", false), res(one, "new", false)})
	for _, want := range []string{
		"| Task | both before | both after | new before | new after | old before | old after |",
		"| " + one + " | FAIL | pass | – | FAIL | pass | – |",
		"| " + two + " | – | 1/2 | – | – | – | – |",
		"| **all** | **0/1** | **2/3** | **0/0** | **0/1** | **1/1** | **0/0** |",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("no line %q in\n%s", want, got)
		}
	}
}

func TestLaterFileReplacesTheSameRuns(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, rs ...Result) string {
		b, _ := json.Marshal(rs)
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := write("a.json", res("one", "api", false), res("one", "api", false), res("one", "claude", false), res("two", "api", true))
	b := write("b.json", res("one", "api", true))
	got, err := loadMerged(a + " + " + b)
	if err != nil {
		t.Fatal(err)
	}
	n := count(got, func(r Result) string { return r.Task })
	if len(got) != 3 || n[cell{"one", "api"}] != (tally{1, 1}) || n[cell{"one", "claude"}] != (tally{0, 1}) || n[cell{"two", "api"}] != (tally{1, 1}) {
		t.Errorf("%v", n)
	}
	if _, err := loadMerged(a + "+" + filepath.Join(dir, "none.json")); err == nil {
		t.Error("a file that does not exist is no error")
	}
}
