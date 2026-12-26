package appevents

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// VerifyGitHub checks the X-Hub-Signature-256 header of a webhook.
func VerifyGitHub(secret, header string, body []byte) bool {
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	return secret != "" && err == nil && strings.HasPrefix(header, "sha256=") && hmac.Equal(got, mac(secret, body))
}

func mac(secret string, body []byte) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return m.Sum(nil)
}

type ghUser struct {
	Login string `json:"login"`
}

type ghLabel struct {
	Name string `json:"name"`
}

type ghRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

// ghThing is an issue or a pull request.
type ghThing struct {
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	HTMLURL     string          `json:"html_url"`
	User        ghUser          `json:"user"`
	Labels      []ghLabel       `json:"labels"`
	Assignees   []ghUser        `json:"assignees"`
	Reviewers   []ghUser        `json:"requested_reviewers"`
	Merged      bool            `json:"merged"`
	MergedAt    *time.Time      `json:"merged_at"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	ClosedAt    *time.Time      `json:"closed_at"`
	Head        ghRef           `json:"head"`
	Base        ghRef           `json:"base"`
	PullRequest json.RawMessage `json:"pull_request"`
}

type ghPayload struct {
	Action      string   `json:"action"`
	Issue       *ghThing `json:"issue"`
	PullRequest *ghThing `json:"pull_request"`
	Label       *ghLabel `json:"label"`
	Assignee    *ghUser  `json:"assignee"`
	Reviewer    *ghUser  `json:"requested_reviewer"`
	Comment     *struct {
		ID        int64     `json:"id"`
		Body      string    `json:"body"`
		HTMLURL   string    `json:"html_url"`
		User      ghUser    `json:"user"`
		CreatedAt time.Time `json:"created_at"`
	} `json:"comment"`
	Review *struct {
		ID          int64     `json:"id"`
		Body        string    `json:"body"`
		State       string    `json:"state"`
		HTMLURL     string    `json:"html_url"`
		User        ghUser    `json:"user"`
		SubmittedAt time.Time `json:"submitted_at"`
	} `json:"review"`
	Release *struct {
		ID          int64     `json:"id"`
		Name        string    `json:"name"`
		TagName     string    `json:"tag_name"`
		Body        string    `json:"body"`
		HTMLURL     string    `json:"html_url"`
		Author      ghUser    `json:"author"`
		PublishedAt time.Time `json:"published_at"`
	} `json:"release"`
	CheckSuite *struct {
		ID         int64     `json:"id"`
		Conclusion string    `json:"conclusion"`
		HeadBranch string    `json:"head_branch"`
		HeadSHA    string    `json:"head_sha"`
		UpdatedAt  time.Time `json:"updated_at"`
	} `json:"check_suite"`
	Repository struct {
		FullName string `json:"full_name"`
		HTMLURL  string `json:"html_url"`
	} `json:"repository"`
	Sender ghUser `json:"sender"`
}

// FromGitHubWebhook reads a delivery; kind is the X-GitHub-Event header. ok
// is false for deliveries that are no event of the catalog.
func FromGitHubWebhook(kind string, body []byte) (e Event, ok bool, err error) {
	var p ghPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return e, false, fmt.Errorf("the GitHub delivery is not valid JSON: %w", err)
	}
	e, ok = githubEvent(kind, p, p.Repository.FullName, p.Sender.Login, time.Time{})
	return e, ok, nil
}

// GitHubAnswers are what a check of a repository asked GitHub for. A part
// that is not needed may be nil.
type GitHubAnswers struct {
	Repo   string
	Events []byte // GET /repos/{repo}/events
	Pulls  []byte // GET /repos/{repo}/pulls?state=all&sort=updated&direction=desc
	// Changes tells who got a label, a person or a review request, and when.
	Changes []byte // GET /repos/{repo}/issues/events
	Runs    []byte // GET /repos/{repo}/actions/runs?status=completed
}

// Read returns the events in the answers, oldest first. Pull requests come
// from their own list: the event list has them without title, text, address
// and times. That list shows states, not happenings, so most of its events
// were there at the check before; the caller drops keys it has seen.
func (a GitHubAnswers) Read() ([]Event, error) {
	var pulls []*ghThing
	if a.Pulls != nil {
		if err := json.Unmarshal(a.Pulls, &pulls); err != nil {
			return nil, unreadable(err)
		}
	}
	byNumber := map[int]*ghThing{}
	var out []Event
	for _, t := range pulls {
		byNumber[t.Number] = t
		out = append(out, pullEvents(a.Repo, t)...)
	}
	if a.Events != nil {
		more, err := eventList(a.Events, byNumber)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	if a.Changes != nil {
		// The event list has some of these, too, with other times.
		out = slices.DeleteFunc(out, func(e Event) bool { return e.Name == "issue.labeled" || e.Name == "issue.assigned" })
		more, err := changeList(a.Repo, a.Changes, byNumber)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	if a.Runs != nil {
		more, err := runList(a.Repo, a.Runs)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	slices.SortStableFunc(out, func(x, y Event) int { return x.At.Compare(y.At) })
	return out, nil
}

func unreadable(err error) error {
	return fmt.Errorf("GitHub sent an answer Acorn cannot read: %w", err)
}

// pullEvents are the events that led to the state of a pull request.
func pullEvents(repo string, t *ghThing) []Event {
	var out []Event
	add := func(p ghPayload, actor string) *Event {
		p.PullRequest = t
		e, ok := githubEvent("pull_request", p, repo, actor, time.Time{})
		if !ok {
			return &Event{}
		}
		out = append(out, e)
		return &out[len(out)-1]
	}
	opened := add(ghPayload{Action: "opened"}, t.User.Login).Key
	if t.Head.SHA != "" {
		// The first commit belongs to the opening, not to an update.
		add(ghPayload{Action: "synchronize"}, "").After = opened
	}
	if t.ClosedAt != nil || t.MergedAt != nil {
		add(ghPayload{Action: "closed"}, "")
	}
	return out
}

func eventList(body []byte, pulls map[int]*ghThing) ([]Event, error) {
	var list []struct {
		Type  string `json:"type"`
		Actor ghUser `json:"actor"`
		Repo  struct {
			Name string `json:"name"`
		} `json:"repo"`
		Payload   ghPayload `json:"payload"`
		CreatedAt time.Time `json:"created_at"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, unreadable(err)
	}
	kinds := map[string]string{"IssuesEvent": "issues", "IssueCommentEvent": "issue_comment",
		"PullRequestReviewEvent": "pull_request_review", "PullRequestReviewCommentEvent": "pull_request_review_comment", "ReleaseEvent": "release"}
	var out []Event
	for _, it := range list {
		p := it.Payload
		if it.Type == "PullRequestReviewEvent" && p.Action == "created" {
			p.Action = "submitted" // the list and the webhook name it differently
		}
		if p.PullRequest != nil {
			if full := pulls[p.PullRequest.Number]; full != nil {
				p.PullRequest = full
			}
		}
		if e, ok := githubEvent(kinds[it.Type], p, it.Repo.Name, it.Actor.Login, it.CreatedAt); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// changeList reads labels, assignments and review requests.
func changeList(repo string, body []byte, pulls map[int]*ghThing) ([]Event, error) {
	var list []struct {
		Event     string    `json:"event"`
		Actor     ghUser    `json:"actor"`
		CreatedAt time.Time `json:"created_at"`
		Issue     *ghThing  `json:"issue"`
		Label     *ghLabel  `json:"label"`
		Assignee  *ghUser   `json:"assignee"`
		Reviewer  *ghUser   `json:"requested_reviewer"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, unreadable(err)
	}
	var out []Event
	for _, it := range list {
		if it.Issue == nil {
			continue
		}
		t := *it.Issue
		p, kind := ghPayload{Action: it.Event, Label: it.Label, Assignee: it.Assignee, Reviewer: it.Reviewer}, ""
		isPull := len(t.PullRequest) > 0 && string(t.PullRequest) != "null"
		switch {
		case it.Event == "review_requested" && isPull:
			kind = "pull_request"
			if full := pulls[t.Number]; full != nil {
				t = *full
			}
			p.PullRequest = &t
		case (it.Event == "labeled" || it.Event == "assigned") && !isPull:
			kind = "issues"
			p.Issue = &t
		default:
			continue
		}
		t.UpdatedAt = it.CreatedAt // when this happened
		if e, ok := githubEvent(kind, p, repo, it.Actor.Login, it.CreatedAt); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

func runList(repo string, body []byte) ([]Event, error) {
	var res struct {
		Runs []struct {
			SuiteID    int64     `json:"check_suite_id"`
			Name       string    `json:"name"`
			Title      string    `json:"display_title"`
			Conclusion string    `json:"conclusion"`
			Branch     string    `json:"head_branch"`
			HTMLURL    string    `json:"html_url"`
			Actor      ghUser    `json:"actor"`
			UpdatedAt  time.Time `json:"updated_at"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, unreadable(err)
	}
	var out []Event
	for _, r := range res.Runs {
		name := checksName(r.Conclusion)
		if name == "" {
			continue
		}
		out = append(out, Event{Source: GitHub, Name: name, Key: checksKey(repo, r.SuiteID, r.UpdatedAt), At: r.UpdatedAt,
			Title: r.Name + ": " + r.Title, URL: r.HTMLURL, Actor: r.Actor.Login,
			Fields: fields("repo", repo, "branch", r.Branch, "actor", r.Actor.Login, "title", r.Title)})
	}
	return out, nil
}

func checksName(conclusion string) string {
	switch conclusion {
	case "success":
		return "checks.passed"
	case "failure", "timed_out", "startup_failure":
		return "checks.failed"
	}
	return "" // cancelled, skipped, neutral, or still running
}

// checksKey has the time: a suite that runs again is a new event.
func checksKey(repo string, suite int64, at time.Time) string {
	return fmt.Sprintf("github:%s:checks:%d:%d", repo, suite, at.Unix())
}

// githubEvent reads one happening. at is when it was, for payloads that do
// not say it themselves. ok is false when it is no event of the catalog.
func githubEvent(kind string, p ghPayload, repo, actor string, at time.Time) (e Event, ok bool) {
	switch {
	case kind == "issues" && p.Issue != nil:
		return issueEvent(p, repo, actor, at)
	case kind == "pull_request" && p.PullRequest != nil:
		return pullEvent(p, repo, actor, at)
	case (kind == "issue_comment" || kind == "pull_request_review_comment") && p.Comment != nil && p.Action == "created":
		return commentEvent(kind, p, repo, actor, at)
	case kind == "pull_request_review" && p.Review != nil && p.PullRequest != nil && p.Action == "submitted":
		return reviewEvent(p, repo, actor, at), true
	case kind == "release" && p.Release != nil && p.Action == "published":
		return releaseEvent(p, repo, actor, at), true
	case kind == "check_suite" && p.CheckSuite != nil && p.Action == "completed":
		return suiteEvent(p, repo, actor, at)
	}
	return Event{}, false
}

// thingEvent is an event of an issue or a pull request. The key names it
// within the repository.
func thingEvent(name, repo, actor string, t *ghThing, at time.Time, key string, a ...any) Event {
	e := Event{Source: GitHub, Name: name, Key: "github:" + repo + ":" + fmt.Sprintf(key, a...), At: at, Actor: actor,
		Title: fmt.Sprintf("%s#%d %s", repo, t.Number, t.Title), URL: t.HTMLURL, Text: t.Body,
		Fields: fields("repo", repo, "author", t.User.Login, "actor", actor, "title", t.Title, "text", t.Body, "branch", t.Base.Ref)}
	for _, l := range t.Labels {
		e.Fields["label"] = append(e.Fields["label"], l.Name)
	}
	for _, u := range t.Assignees {
		e.Fields["assignee"] = append(e.Fields["assignee"], u.Login)
	}
	for _, u := range t.Reviewers {
		e.Fields["reviewer"] = append(e.Fields["reviewer"], u.Login)
	}
	return e
}

func issueEvent(p ghPayload, repo, actor string, at time.Time) (Event, bool) {
	t := p.Issue
	at = cmp.Or(t.UpdatedAt, at)
	switch {
	case p.Action == "opened":
		return thingEvent("issue.opened", repo, actor, t, cmp.Or(t.CreatedAt, at), "issue:%d:opened", t.Number), true
	case p.Action == "closed":
		at = timeOr(t.ClosedAt, at)
		return thingEvent("issue.closed", repo, actor, t, at, "issue:%d:closed:%d", t.Number, at.Unix()), true
	case p.Action == "labeled" && p.Label != nil:
		e := thingEvent("issue.labeled", repo, actor, t, at, "issue:%d:labeled:%s:%d", t.Number, p.Label.Name, at.Unix())
		// Only the new label counts, or every label would match again.
		e.Fields["label"] = []string{p.Label.Name}
		return e, true
	case p.Action == "assigned" && p.Assignee != nil:
		e := thingEvent("issue.assigned", repo, actor, t, at, "issue:%d:assigned:%s:%d", t.Number, p.Assignee.Login, at.Unix())
		e.Fields["assignee"] = []string{p.Assignee.Login}
		return e, true
	}
	return Event{}, false
}

func pullEvent(p ghPayload, repo, actor string, at time.Time) (Event, bool) {
	t := p.PullRequest
	at = cmp.Or(t.UpdatedAt, at)
	switch {
	case p.Action == "opened":
		return thingEvent("pull_request.opened", repo, actor, t, cmp.Or(t.CreatedAt, at), "pr:%d:opened", t.Number), true
	case p.Action == "synchronize":
		return thingEvent("pull_request.updated", repo, actor, t, at, "pr:%d:updated:%s", t.Number, t.Head.SHA), true
	case p.Action == "review_requested" && p.Reviewer != nil:
		e := thingEvent("pull_request.review_requested", repo, actor, t, at, "pr:%d:review_requested:%s:%d", t.Number, p.Reviewer.Login, at.Unix())
		e.Fields["reviewer"] = []string{p.Reviewer.Login}
		return e, true
	case p.Action == "merged", p.Action == "closed" && (t.Merged || t.MergedAt != nil):
		return thingEvent("pull_request.merged", repo, actor, t, timeOr(t.MergedAt, at), "pr:%d:merged", t.Number), true
	case p.Action == "closed":
		at = timeOr(t.ClosedAt, at)
		return thingEvent("pull_request.closed", repo, actor, t, at, "pr:%d:closed:%d", t.Number, at.Unix()), true
	}
	return Event{}, false
}

func commentEvent(kind string, p ghPayload, repo, actor string, at time.Time) (Event, bool) {
	t := cmp.Or(p.Issue, p.PullRequest)
	if t == nil {
		return Event{}, false
	}
	e := thingEvent("comment.created", repo, actor, t, cmp.Or(p.Comment.CreatedAt, at), "%s:%d", kind, p.Comment.ID)
	e.URL, e.Text = p.Comment.HTMLURL, p.Comment.Body
	e.Fields["text"] = []string{p.Comment.Body}
	return e, true
}

func reviewEvent(p ghPayload, repo, actor string, at time.Time) Event {
	r := p.Review
	e := thingEvent("review.submitted", repo, actor, p.PullRequest, cmp.Or(r.SubmittedAt, at), "review:%d", r.ID)
	e.Title += " (" + strings.ReplaceAll(strings.ToLower(r.State), "_", " ") + ")"
	e.URL, e.Text = r.HTMLURL, r.Body
	e.Fields["text"], e.Fields["reviewer"] = []string{r.Body}, []string{r.User.Login}
	return e
}

func releaseEvent(p ghPayload, repo, actor string, at time.Time) Event {
	r := p.Release
	name := cmp.Or(r.Name, r.TagName)
	return Event{Source: GitHub, Name: "release.published", Key: fmt.Sprintf("github:%s:release:%d", repo, r.ID), At: cmp.Or(r.PublishedAt, at),
		Actor: actor, Title: repo + " " + name, URL: r.HTMLURL, Text: r.Body,
		Fields: fields("repo", repo, "author", r.Author.Login, "actor", actor, "title", name, "text", r.Body)}
}

func suiteEvent(p ghPayload, repo, actor string, at time.Time) (Event, bool) {
	c := p.CheckSuite
	name := checksName(c.Conclusion)
	at = cmp.Or(c.UpdatedAt, at)
	return Event{Source: GitHub, Name: name, Key: checksKey(repo, c.ID, at), At: at,
		Actor: actor, Title: fmt.Sprintf("%s checks on %s", repo, c.HeadBranch), URL: p.Repository.HTMLURL + "/commit/" + c.HeadSHA + "/checks",
		Fields: fields("repo", repo, "branch", c.HeadBranch, "actor", actor)}, name != ""
}

func timeOr(t *time.Time, or time.Time) time.Time {
	if t == nil {
		return or
	}
	return cmp.Or(*t, or)
}

// fields makes single-valued fields and leaves out empty ones.
func fields(kv ...string) map[string][]string {
	m := map[string][]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			m[kv[i]] = []string{kv[i+1]}
		}
	}
	return m
}
