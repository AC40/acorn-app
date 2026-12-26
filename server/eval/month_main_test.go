package main

import (
	"testing"

	"acorn/eval/month"
)

// Two people can live a month on one machine at the same time: the servers of
// one lane, and what stands beside them, share no port with the other lane.
func TestLanesShareNoPort(t *testing.T) {
	used := map[int]int{}
	for _, first := range []int{7831, 7851} {
		web, mail, err := sidePorts(first, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []int{first, first + 1, first + 2, web, mail} {
			if lane, taken := used[p]; taken {
				t.Errorf("the lanes %d and %d both use port %d", lane, first, p)
			}
			used[p] = first
		}
	}
}

func TestPortsOutsideTheLanesAreRefused(t *testing.T) {
	for _, c := range []struct{ port, runs int }{{7777, 1}, {7830, 1}, {7832, 3}, {7834, 1}, {7851, 4}, {7854, 1}} {
		if _, _, err := sidePorts(c.port, c.runs); err == nil {
			t.Errorf("%d runs from port %d are allowed", c.runs, c.port)
		}
	}
	if _, _, err := sidePorts(7852, 2); err != nil {
		t.Error(err)
	}
}

func TestDayRange(t *testing.T) {
	s := &month.Script{Short: 6, Days: 30}
	for _, c := range []struct {
		v           string
		first, last int
		bad         bool
	}{
		{"short", 1, 6, false}, {"month", 1, 30, false}, {"4", 4, 4, false}, {"4-6", 4, 6, false},
		{"0", 0, 0, true}, {"6-4", 0, 0, true}, {"29-31", 0, 0, true}, {"all", 0, 0, true}, {"", 0, 0, true},
	} {
		first, last, err := dayRange(c.v, s)
		if first != c.first || last != c.last || (err != nil) != c.bad {
			t.Errorf("%q: %d to %d, %v", c.v, first, last, err)
		}
	}
}
