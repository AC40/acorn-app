package appevents

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

const (
	GitHub   = "github"
	Linear   = "linear"
	Email    = "email"
	Calendar = "calendar"
)

type Event struct {
	Source string              `json:"source"`
	Name   string              `json:"name"`
	Key    string              `json:"key"`
	After  string              `json:"-"`
	Alt    []string            `json:"-"`
	At     time.Time           `json:"at"`
	Title  string              `json:"title"`
	URL    string              `json:"url,omitempty"`
	Actor  string              `json:"actor,omitempty"`
	Fields map[string][]string `json:"fields,omitempty"`
	Text   string              `json:"text,omitempty"`
	Forged bool                `json:"forged,omitempty"`
}

func (e Event) Matches(names []string, filters []domain.Filter) bool {
	if len(names) > 0 && !slices.Contains(names, e.Name) {
		return false
	}
	for _, f := range filters {
		if !holds(f, e) {
			return false
		}
	}
	return true
}

func holds(f domain.Filter, e Event) bool {
	have := e.Fields[f.Field]
	hit := false
	for _, want := range f.Values {
		want = strings.ToLower(strings.TrimSpace(want))
		if want == "" {
			continue
		}
		for _, h := range have {
			h = strings.ToLower(h)
			if h == want || f.Op == domain.OpContains && strings.Contains(h, want) {
				hit = true
			}
		}
	}
	if f.Op == domain.OpNot {
		return !hit
	}
	return hit
}

type EventDef struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type FieldDef struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Example string `json:"example"`
	Text    bool   `json:"text,omitempty"`
}

type SourceDef struct {
	ID      string     `json:"id"`
	Label   string     `json:"label"`
	Events  []EventDef `json:"events"`
	Fields  []FieldDef `json:"fields"`
	Account string     `json:"account"`
	Instant bool       `json:"instant"`
}

func Catalog() []SourceDef {
	return []SourceDef{
		{ID: Email, Label: "Email", Account: "required",
			Events: []EventDef{{"message.received", "New mail"}},
			Fields: []FieldDef{{"from", "Sender", "anna@example.com", true}, {"to", "Recipient", "team@example.com", true},
				{"subject", "Subject", "Invoice", true}}},
		{ID: GitHub, Label: "GitHub", Account: "optional", Instant: true,
			Events: []EventDef{
				{"issue.opened", "Issue opened"}, {"issue.closed", "Issue closed"}, {"issue.labeled", "Issue gets a label"},
				{"issue.assigned", "Issue assigned"}, {"comment.created", "Comment on an issue or pull request"},
				{"pull_request.opened", "Pull request opened"}, {"pull_request.updated", "New commits in a pull request"},
				{"pull_request.review_requested", "Review requested"}, {"pull_request.merged", "Pull request merged"},
				{"pull_request.closed", "Pull request closed without a merge"}, {"review.submitted", "Review submitted"},
				{"checks.failed", "Checks failed"}, {"checks.passed", "Checks passed"}, {"release.published", "Release published"}},
			Fields: []FieldDef{{"author", "Author", "octocat", false},
				{"actor", "Who did it", "octocat", false}, {"label", "Label", "bug", false}, {"assignee", "Assignee", "octocat", false},
				{"reviewer", "Reviewer", "octocat", false}, {"branch", "Branch", "main", false}, {"title", "Title", "crash", true},
				{"text", "Text", "@me", true}}},
		{ID: Linear, Label: "Linear", Account: "required", Instant: true,
			Events: []EventDef{{"issue.created", "Issue created"}, {"issue.state_changed", "Issue changes state"},
				{"issue.assigned", "Issue assigned"}, {"comment.created", "Comment"}},
			Fields: []FieldDef{{"team", "Team", "ENG", false}, {"project", "Project", "Website", false}, {"state", "State", "In Review", false},
				{"assignee", "Assignee", "Anna", false}, {"label", "Label", "Bug", false}, {"priority", "Priority", "Urgent", false},
				{"title", "Title", "crash", true}, {"text", "Text", "@me", true}}},
		{ID: Calendar, Label: "Calendar", Account: "none",
			Events: []EventDef{{"event.created", "New event"}, {"event.changed", "Event changed"}, {"event.starts_soon", "Event starts soon"}},
			Fields: []FieldDef{{"calendar", "Calendar", "Work", false}, {"title", "Title", "Review", true},
				{"attendee", "Attendee", "anna@example.com", true}, {"location", "Place", "Berlin", true}}},
	}
}

func Check(source string, names []string, filters []domain.Filter) error {
	i := slices.IndexFunc(Catalog(), func(s SourceDef) bool { return s.ID == source })
	if i < 0 {
		return fmt.Errorf("unknown app %q; use email, github, linear or calendar", source)
	}
	def := Catalog()[i]
	if len(names) == 0 {
		return fmt.Errorf("pick at least one %s event", def.Label)
	}
	for _, n := range names {
		if !slices.ContainsFunc(def.Events, func(e EventDef) bool { return e.Name == n }) {
			var all []string
			for _, e := range def.Events {
				all = append(all, e.Name)
			}
			return fmt.Errorf("%s has no event %q; it has %s", def.Label, n, strings.Join(all, ", "))
		}
	}
	for _, f := range filters {
		j := slices.IndexFunc(def.Fields, func(d FieldDef) bool { return d.Name == f.Field })
		if j < 0 {
			var all []string
			for _, d := range def.Fields {
				all = append(all, d.Name)
			}
			return fmt.Errorf("%s events have no field %q; filters can use %s", def.Label, f.Field, strings.Join(all, ", "))
		}
		if !slices.Contains([]string{"", domain.OpIs, domain.OpContains, domain.OpNot}, f.Op) {
			return fmt.Errorf("a filter can be \"is\", \"contains\" or \"not\", not %q", f.Op)
		}
		if !slices.ContainsFunc(f.Values, func(v string) bool { return strings.TrimSpace(v) != "" }) {
			return fmt.Errorf("the filter %q has no value", def.Fields[j].Label)
		}
	}
	return nil
}
