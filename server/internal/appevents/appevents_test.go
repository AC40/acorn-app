package appevents

import (
	"encoding/hex"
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
		{[]domain.Filter{{Field: "title", Op: domain.OpContains, Values: []string{" "}}}, false}, // an empty value must not match all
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
	if s := ok(GitHub, []string{"issue.opened"}, domain.Filter{Field: "label", Values: []string{"bug"}}); s != "" {
		t.Error(s)
	}
	for want, got := range map[string]string{
		"unknown app":    ok("jira", []string{"x"}),
		"at least one":   ok(GitHub, nil),
		"has no event":   ok(GitHub, []string{"issue.exploded"}),
		"have no field":  ok(Email, []string{"message.received"}, domain.Filter{Field: "label", Values: []string{"x"}}),
		"has no value":   ok(Email, []string{"message.received"}, domain.Filter{Field: "from", Values: []string{" "}}),
		"\"is\", \"cont": ok(Email, []string{"message.received"}, domain.Filter{Field: "from", Op: "like", Values: []string{"x"}}),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}
}

func TestVerifyGitHub(t *testing.T) {
	// The example of GitHub's documentation.
	const sig = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	if !VerifyGitHub("It's a Secret to Everybody", sig, []byte("Hello, World!")) {
		t.Error("the right signature was refused")
	}
	for _, bad := range []string{"", "sha256=", sig[7:], sig[:len(sig)-1] + "8"} {
		if VerifyGitHub("It's a Secret to Everybody", bad, []byte("Hello, World!")) {
			t.Errorf("%q accepted", bad)
		}
	}
	if VerifyGitHub("", "sha256="+hex.EncodeToString(mac("", []byte("x"))), []byte("x")) {
		t.Error("accepted without a secret")
	}
}

func TestGitHubWebhook(t *testing.T) {
	const repo = `"repository":{"full_name":"a/b","html_url":"https://github.com/a/b"},"sender":{"login":"eve"}`
	const pr = `{"number":7,"title":"Fix it","html_url":"https://github.com/a/b/pull/7","user":{"login":"bob"},"labels":[{"name":"bug"}],
		"head":{"ref":"fix","sha":"abc"},"base":{"ref":"main"},"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-03T00:00:00Z"`
	const issue = `{"number":3,"title":"Crash","html_url":"u","user":{"login":"bob"},"labels":[{"name":"bug"},{"name":"p1"}],"assignees":[{"login":"anna"},{"login":"cy"}],
		"created_at":"2026-01-02T03:04:05Z","updated_at":"1970-01-01T00:02:00Z"`
	for _, c := range []struct{ kind, body, name, key string }{
		{"pull_request", `{"action":"opened","pull_request":` + pr + `},` + repo + `}`, "pull_request.opened", "github:a/b:pr:7:opened"},
		{"pull_request", `{"action":"synchronize","pull_request":` + pr + `},` + repo + `}`, "pull_request.updated", "github:a/b:pr:7:updated:abc"},
		{"pull_request", `{"action":"closed","pull_request":` + pr + `,"merged":true,"merged_at":"2026-01-04T00:00:00Z"},` + repo + `}`, "pull_request.merged", "github:a/b:pr:7:merged"},
		{"pull_request", `{"action":"closed","pull_request":` + pr + `,"closed_at":"1970-01-01T00:01:00Z"},` + repo + `}`, "pull_request.closed", "github:a/b:pr:7:closed:60"},
		{"pull_request_review", `{"action":"submitted","review":{"id":5,"state":"changes_requested","user":{"login":"eve"}},"pull_request":` + pr + `},` + repo + `}`, "review.submitted", "github:a/b:review:5"},
		{"check_suite", `{"action":"completed","check_suite":{"id":9,"conclusion":"failure","head_branch":"main","updated_at":"1970-01-01T00:01:00Z"},` + repo + `}`, "checks.failed", "github:a/b:checks:9:60"},
		{"check_suite", `{"action":"completed","check_suite":{"id":9,"conclusion":"cancelled"},` + repo + `}`, "", ""},
		{"issues", `{"action":"opened","issue":` + issue + `},` + repo + `}`, "issue.opened", "github:a/b:issue:3:opened"},
		{"issues", `{"action":"closed","issue":` + issue + `,"closed_at":"1970-01-01T00:01:00Z"},` + repo + `}`, "issue.closed", "github:a/b:issue:3:closed:60"},
		{"issues", `{"action":"labeled","label":{"name":"p1"},"issue":` + issue + `},` + repo + `}`, "issue.labeled", "github:a/b:issue:3:labeled:p1:120"},
		{"issues", `{"action":"assigned","assignee":{"login":"cy"},"issue":` + issue + `},` + repo + `}`, "issue.assigned", "github:a/b:issue:3:assigned:cy:120"},
		{"issues", `{"action":"labeled","issue":` + issue + `},` + repo + `}`, "", ""},
		{"issue_comment", `{"action":"created","comment":{"id":4,"body":"me too"},"issue":` + issue + `},` + repo + `}`, "comment.created", "github:a/b:issue_comment:4"},
		{"pull_request_review_comment", `{"action":"created","comment":{"id":4,"body":"a typo"},"pull_request":` + pr + `},` + repo + `}`, "comment.created", "github:a/b:pull_request_review_comment:4"},
		{"issue_comment", `{"action":"deleted","comment":{"id":4},"issue":` + issue + `},` + repo + `}`, "", ""},
		{"release", `{"action":"published","release":{"id":8,"tag_name":"v2","body":"Faster"},` + repo + `}`, "release.published", "github:a/b:release:8"},
		{"release", `{"action":"created","release":{"id":8,"tag_name":"v2"},` + repo + `}`, "", ""},
		{"ping", `{"zen":"x",` + repo + `}`, "", ""},
		{"pull_request", `{"action":"edited","pull_request":` + pr + `},` + repo + `}`, "", ""},
	} {
		e, ok, err := FromGitHubWebhook(c.kind, []byte(c.body))
		if err != nil || ok != (c.name != "") || ok && (e.Name != c.name || e.Key != c.key || e.Title == "" || e.Actor != "eve") {
			t.Errorf("%s: %v %v %+v", c.name, ok, err, e)
		}
	}
	if _, _, err := FromGitHubWebhook("issues", []byte("{")); err == nil {
		t.Error("broken JSON accepted")
	}
}

// The webhook and the list tell of the same thing: a routine must start once.
func TestOneKeyForWebhookAndList(t *testing.T) {
	const repo = `"repository":{"full_name":"a/b"},"sender":{"login":"eve"}`
	const issue = `{"number":3,"title":"Crash","created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-03T00:00:00Z","closed_at":"2026-01-02T09:00:00Z"}`
	for _, c := range []struct{ kind, listed, payload string }{
		{"issues", "IssuesEvent", `"action":"opened","issue":` + issue},
		{"issues", "IssuesEvent", `"action":"closed","issue":` + issue},
		{"issue_comment", "IssueCommentEvent", `"action":"created","comment":{"id":4,"created_at":"2026-01-02T04:00:00Z"},"issue":` + issue},
		{"pull_request_review_comment", "PullRequestReviewCommentEvent", `"action":"created","comment":{"id":4,"created_at":"2026-01-02T04:00:00Z"},"pull_request":{"number":7}`},
		{"release", "ReleaseEvent", `"action":"published","release":{"id":8,"tag_name":"v2","published_at":"2026-01-02T04:00:00Z"}`},
	} {
		hook, ok, err := FromGitHubWebhook(c.kind, []byte(`{`+c.payload+`,`+repo+`}`))
		if !ok || err != nil {
			t.Fatalf("%s: %v %v", c.payload, ok, err)
		}
		list, err := GitHubAnswers{Repo: "a/b", Events: []byte(`[{"type":"` + c.listed + `","actor":{"login":"eve"},"repo":{"name":"a/b"},"created_at":"2026-01-02T04:00:07Z","payload":{` + c.payload + `}}]`)}.Read()
		if err != nil || len(list) != 1 || list[0].Key != hook.Key || !list[0].At.Equal(hook.At) {
			t.Errorf("webhook %s at %s, list %+v %v", hook.Key, hook.At, list, err)
		}
	}
}

// The event list names pull requests by number only, as GitHub really
// sends it since 2025; title and address come from the list of pulls.
func TestGitHubAnswers(t *testing.T) {
	es, err := GitHubAnswers{Repo: "a/b",
		Events: []byte(`[
			{"type":"PullRequestReviewEvent","actor":{"login":"eve"},"repo":{"name":"a/b"},"created_at":"2026-01-02T05:00:00Z",
			 "payload":{"action":"created","review":{"id":5,"state":"approved","user":{"login":"eve"}},"pull_request":{"number":7}}},
			{"type":"WatchEvent","actor":{"login":"x"},"repo":{"name":"a/b"},"payload":{"action":"started"}},
			{"type":"IssuesEvent","actor":{"login":"bob"},"repo":{"name":"a/b"},"created_at":"2026-01-02T01:00:00Z",
			 "payload":{"action":"labeled","label":{"name":"p1"},"issue":{"number":3,"title":"Crash","html_url":"u","labels":[{"name":"bug"},{"name":"p1"}],"updated_at":"2026-01-02T01:00:00Z"}}}]`),
		Pulls: []byte(`[{"number":7,"title":"Fix it","html_url":"https://github.com/a/b/pull/7","user":{"login":"bob"},"head":{"sha":"abc"},
			"requested_reviewers":[{"login":"anna"}],"created_at":"2026-01-02T03:00:00Z","updated_at":"2026-01-02T04:00:00Z"}]`),
		Changes: []byte(`[{"event":"labeled","actor":{"login":"bob"},"created_at":"2026-01-02T01:00:01Z","label":{"name":"p1"},"issue":{"number":3,"title":"Crash","labels":[{"name":"bug"},{"name":"p1"}]}},
			{"event":"review_requested","actor":{"login":"bob"},"created_at":"2026-01-02T04:30:00Z","requested_reviewer":{"login":"anna"},"issue":{"number":7,"pull_request":{"url":"x"}}}]`),
		Runs: []byte(`{"workflow_runs":[{"check_suite_id":9,"name":"CI","display_title":"Fix it","conclusion":"failure","head_branch":"main","updated_at":"2026-01-02T06:00:00Z"},
			{"check_suite_id":10,"conclusion":""}]}`)}.Read()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range es {
		got = append(got, e.Name)
	}
	if s := strings.Join(got, " "); s != "issue.labeled pull_request.opened pull_request.updated pull_request.review_requested review.submitted checks.failed" {
		t.Fatal(s)
	}
	if l := es[0].Fields["label"]; len(l) != 1 || l[0] != "p1" {
		t.Errorf("an old label counts as new: %v", l)
	}
	if es[2].After != es[1].Key {
		t.Error("the first commit counts as an update")
	}
	if es[4].Title != "a/b#7 Fix it (approved)" {
		t.Errorf("review %q", es[4].Title)
	}
	if _, err := (GitHubAnswers{Repo: "a/b", Events: []byte(`{"message":"Not Found"}`)}).Read(); err == nil {
		t.Error("an error answer was taken for a list")
	}
}
