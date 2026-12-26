package life

import (
	"errors"
	"io/fs"
	"testing"
)

func TestSetsAreSound(t *testing.T) {
	for _, set := range []string{"work", "held"} {
		s, err := Load(set)
		if set == "held" && errors.Is(err, fs.ErrNotExist) {
			t.Logf("no %s set: the public copy leaves it out", set)
			continue
		}
		if err != nil {
			if set == "held" {
				t.Fatal("the held set does not parse")
			}
			t.Fatal(err)
		}
		values, steps := 0, 0
		for _, f := range s.Facts {
			values += len(f.Values)
		}
		for _, p := range s.Parts {
			steps += len(p.Steps)
			t.Logf("%s part %d: %d values told, %d steps", set, p.N, s.Told(p.End), len(p.Steps))
		}
		by := map[string]int{}
		for _, a := range s.Asks {
			by[a.Kind]++
		}
		t.Logf("%s: %d facts, %d values, %d steps, %d questions %v", set, len(s.Facts), values, steps, len(s.Asks), by)
		if values < 250 || len(s.Asks) < 90 {
			t.Errorf("%s is too small", set)
		}
		for _, k := range kinds {
			if by[k.Name] == 0 {
				t.Errorf("%s has no question of the kind %q", set, k.Name)
			}
		}
	}
}
