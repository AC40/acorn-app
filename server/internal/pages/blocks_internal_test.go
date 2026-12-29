package pages

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCodeFencesAreTheSameAsInTheApps(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../apple/AcornKit/Tests/Contract/code-fences.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Opens  []struct{ Line, Marks, Info string }
		Text   []string
		Inside []struct {
			Open, Line string
			Closes     bool
		}
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Opens) == 0 || len(cases.Text) == 0 || len(cases.Inside) == 0 {
		t.Fatal("the file has no cases")
	}
	for _, c := range cases.Opens {
		var f fence
		if kind := f.next(c.Line); kind != fenceOpens || f.mark != c.Marks || f.info != c.Info {
			t.Errorf("%q: kind %d, marks %q, info %q", c.Line, kind, f.mark, f.info)
		}
	}
	for _, line := range cases.Text {
		var f fence
		if kind := f.next(line); kind != textLine {
			t.Errorf("%q: kind %d", line, kind)
		}
	}
	for _, c := range cases.Inside {
		var f fence
		f.next(c.Open)
		if got := f.next(c.Line) == fenceCloses; got != c.Closes {
			t.Errorf("%q then %q: closes %v", c.Open, c.Line, got)
		}
	}
}
