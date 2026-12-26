package main

import (
	"errors"
	"testing"
)

func TestLimitStopsARun(t *testing.T) {
	for _, c := range []struct {
		name  string
		l     reading
		err   error
		blind bool
		stops bool
	}{
		{"far from the limit", reading{Session: 10, Week: 39}, nil, false, false},
		{"the week is used up to the mark", reading{Week: 40}, nil, false, true},
		{"the session is nearly used up", reading{Session: 90}, nil, false, true},
		{"the mark counts with -blind too", reading{Week: 40}, nil, true, true},
		{"the limit cannot be read", reading{}, errors.New("the sign-in has expired"), false, true},
		{"the limit cannot be read, with -blind", reading{}, errors.New("the sign-in has expired"), true, false},
	} {
		g := &limitGuard{maxWeek: 40, blind: c.blind, read: func() (reading, error) { return c.l, c.err }}
		if err := g.Check(); (err != nil) != c.stops {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestBlindRunAsksForTheLimitOnce(t *testing.T) {
	asked := 0
	g := &limitGuard{maxWeek: 40, blind: true, read: func() (reading, error) { asked++; return reading{}, errors.New("no answer") }}
	for range 3 {
		if err := g.Check(); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}
}
