package engine

import (
	"strings"
	"testing"
)

func TestJoinNames(t *testing.T) {
	a, b, c := "Aleksandra Wiśniewska-Kowalczyk", "Christopher Montgomery-Featherstone III", "Bartholomew Fitzgerald"
	for _, x := range []struct {
		names []string
		want  string
	}{
		{nil, "Group"},
		{[]string{"Ana"}, "Ana"},
		{[]string{"Ana", "Ben", "Cy"}, "Ana, Ben and Cy"},
		{[]string{"Ana", "Ben", "Cy", "Di", "Eve"}, "Ana, Ben, Cy and 2 more"},
		{[]string{a, b, c}, a + " and 2 more"},
		{[]string{strings.Repeat("x", 90), "Ben"}, strings.Repeat("x", 68) + "… and 1 more"},
	} {
		got := joinNames(x.names)
		if len([]rune(got)) > groupNameMax {
			t.Errorf("%d characters: %q", len([]rune(got)), got)
		}
		if got != x.want {
			t.Errorf("got %q, want %q", got, x.want)
		}
	}
}
