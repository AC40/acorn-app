package appevents

import (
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

func githubEvent(kind string, p ghPayload, repo, actor string, at time.Time) (Event, bool) {
	e := Event{Source: GitHub, Actor: actor, At: at}
	key := func(format string, a ...any) { e.Key = "github:" + repo + ":" + fmt.Sprintf(format, a...) }
	set := func(t time.Time) {
		if !t.IsZero() {
			e.At = t
		}
	}
	thing := func(t *ghThing) {
		e.Title, e.URL, e.Text = fmt.Sprintf("%s#%d %s", repo, t.Number, t.Title), t.HTMLURL, t.Body
		e.Fields = fields("repo", repo, "author", t.User.Login, "actor", actor, "title", t.Title, "text", t.Body, "branch", t.Base.Ref)
		for _, l := range t.Labels {
			e.Fields["label"] = append(e.Fields["label"], l.Name)
		}
		for _, a := range t.Assignees {
			e.Fields["assignee"] = append(e.Fields["assignee"], a.Login)
		}
		for _, r := range t.Reviewers {
			e.Fields["reviewer"] = append(e.Fields["reviewer"], r.Login)
		}
	}
	switch {
	case kind == "issues" && p.Issue != nil:
		t := p.Issue
		thing(t)
		set(t.UpdatedAt)
		switch p.Action {
		case "opened":
			e.Name = "issue.opened"
			set(t.CreatedAt)
			key("issue:%d:opened", t.Number)
		case "closed":
			e.Name = "issue.closed"
			if t.ClosedAt != nil {
				set(*t.ClosedAt)
			}
			key("issue:%d:closed:%d", t.Number, e.At.Unix())
		case "labeled":
			if p.Label == nil {
				return e, false
			}
			// Only the new label counts, or every label would match again.
			e.Name, e.Fields["label"] = "issue.labeled", []string{p.Label.Name}
			key("issue:%d:labeled:%s:%d", t.Number, p.Label.Name, e.At.Unix())
		case "assigned":
			if p.Assignee == nil {
				return e, false
			}
			e.Name, e.Fields["assignee"] = "issue.assigned", []string{p.Assignee.Login}
			key("issue:%d:assigned:%s:%d", t.Number, p.Assignee.Login, e.At.Unix())
		}
	case kind == "pull_request" && p.PullRequest != nil:
		t := p.PullRequest
		thing(t)
		set(t.UpdatedAt)
		merged := t.Merged || t.MergedAt != nil
		switch {
		case p.Action == "opened":
			e.Name = "pull_request.opened"
			set(t.CreatedAt)
			key("pr:%d:opened", t.Number)
		case p.Action == "synchronize":
			e.Name = "pull_request.updated"
			key("pr:%d:updated:%s", t.Number, t.Head.SHA)
		case p.Action == "review_requested" && p.Reviewer != nil:
			e.Name, e.Fields["reviewer"] = "pull_request.review_requested", []string{p.Reviewer.Login}
			key("pr:%d:review_requested:%s:%d", t.Number, p.Reviewer.Login, e.At.Unix())
		case p.Action == "merged", p.Action == "closed" && merged:
			e.Name = "pull_request.merged"
			if t.MergedAt != nil {
				set(*t.MergedAt)
			}
			key("pr:%d:merged", t.Number)
		case p.Action == "closed":
			e.Name = "pull_request.closed"
			if t.ClosedAt != nil {
				set(*t.ClosedAt)
			}
			key("pr:%d:closed:%d", t.Number, e.At.Unix())
		}
	case (kind == "issue_comment" || kind == "pull_request_review_comment") && p.Comment != nil && p.Action == "created":
		t := p.Issue
		if t == nil {
			t = p.PullRequest
		}
		if t == nil {
			return e, false
		}
		thing(t)
		set(p.Comment.CreatedAt)
		e.Name, e.URL, e.Text = "comment.created", p.Comment.HTMLURL, p.Comment.Body
		e.Fields["text"] = []string{p.Comment.Body}
		key("%s:%d", kind, p.Comment.ID)
	case kind == "pull_request_review" && p.Review != nil && p.PullRequest != nil && p.Action == "submitted":
		thing(p.PullRequest)
		set(p.Review.SubmittedAt)
		e.Name, e.URL, e.Text = "review.submitted", p.Review.HTMLURL, p.Review.Body
		e.Fields["text"], e.Fields["reviewer"] = []string{p.Review.Body}, []string{p.Review.User.Login}
		e.Title += " (" + strings.ReplaceAll(strings.ToLower(p.Review.State), "_", " ") + ")"
		key("review:%d", p.Review.ID)
	case kind == "release" && p.Release != nil && p.Action == "published":
		r := p.Release
		set(r.PublishedAt)
		name := r.Name
		if name == "" {
			name = r.TagName
		}
		e.Name, e.Title, e.URL, e.Text = "release.published", repo+" "+name, r.HTMLURL, r.Body
		e.Fields = fields("repo", repo, "author", r.Author.Login, "actor", actor, "title", name, "text", r.Body)
		key("release:%d", r.ID)
	case kind == "check_suite" && p.CheckSuite != nil && p.Action == "completed":
		c := p.CheckSuite
		set(c.UpdatedAt)
		e.Name = checksName(c.Conclusion)
		e.Title, e.URL = fmt.Sprintf("%s checks on %s", repo, c.HeadBranch), p.Repository.HTMLURL+"/commit/"+c.HeadSHA+"/checks"
		e.Fields = fields("repo", repo, "branch", c.HeadBranch, "actor", actor)
		e.Key = checksKey(repo, c.ID, e.At)
	}
	return e, e.Name != "" && e.Key != ""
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
