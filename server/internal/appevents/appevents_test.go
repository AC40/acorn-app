package appevents

import (
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestFilters(t *testing.T) {
	e := Event{Name: "issue.opened", Fields: map[string][]string{"repo": {"Acme/App"}, "label": {"bug", "p1"}, "title": {"Crash at start"}}}
	for _, c := range []struct {
		f    []domain.Filter
		want bool
	}{
		{nil, true},
		{[]domain.Filter{{Field: "repo", Values: []string{"acme/app"}}}, true},
		{[]domain.Filter{{Field: "repo", Values: []string{"acme"}}}, false},
		{[]domain.Filter{{Field: "label", Values: []string{"feature", "P1"}}}, true},
		{[]domain.Filter{{Field: "title", Op: domain.OpContains, Values: []string{"crash"}}, {Field: "label", Values: []string{"docs"}}}, false},
		{[]domain.Filter{{Field: "label", Op: domain.OpNot, Values: []string{"docs"}}}, true},
		{[]domain.Filter{{Field: "label", Op: domain.OpNot, Values: []string{"bug"}}}, false},
		{[]domain.Filter{{Field: "assignee", Values: []string{"anna"}}}, false},
		{[]domain.Filter{{Field: "title", Op: domain.OpContains, Values: []string{" "}}}, false},
	} {
		if got := e.Matches([]string{"issue.opened"}, c.f); got != c.want {
			t.Errorf("%+v: %v", c.f, got)
		}
	}
	if e.Matches([]string{"issue.closed"}, nil) {
		t.Error("wrong event matched")
	}
}

func TestCheck(t *testing.T) {
	ok := func(src string, names []string, f ...domain.Filter) string {
		if err := Check(src, names, f); err != nil {
			return err.Error()
		}
		return ""
	}
	if s := ok(Calendar, []string{"event.created"}, domain.Filter{Field: "calendar", Values: []string{"Work"}}); s != "" {
		t.Error(s)
	}
	for want, got := range map[string]string{
		"unknown app":    ok("jira", []string{"x"}),
		"at least one":   ok(Calendar, nil),
		"has no event":   ok(Calendar, []string{"event.exploded"}),
		"have no field":  ok(Email, []string{"message.received"}, domain.Filter{Field: "label", Values: []string{"x"}}),
		"has no value":   ok(Email, []string{"message.received"}, domain.Filter{Field: "from", Values: []string{" "}}),
		"\"is\", \"cont": ok(Email, []string{"message.received"}, domain.Filter{Field: "from", Op: "like", Values: []string{"x"}}),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}
}
