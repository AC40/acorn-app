package appevents

import (
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// VerifyLinear checks the Linear-Signature header of a webhook. The time in
// the body is signed too: an old delivery that is sent again is refused.
func VerifyLinear(secret, header string, body []byte, now time.Time) bool {
	got, err := hex.DecodeString(header)
	if secret == "" || err != nil || !hmac.Equal(got, mac(secret, body)) {
		return false
	}
	var p struct {
		Sent int64 `json:"webhookTimestamp"`
	}
	if json.Unmarshal(body, &p) != nil {
		return false
	}
	return now.Sub(time.UnixMilli(p.Sent)).Abs() < 5*time.Minute
}

type liName struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

func (n *liName) name() string {
	if n == nil {
		return ""
	}
	return n.Name
}

// liLabels are a plain list in a webhook and {nodes: []} in the API.
type liLabels []liName

func (l *liLabels) UnmarshalJSON(b []byte) error {
	var plain []liName
	if json.Unmarshal(b, &plain) == nil {
		*l = plain
		return nil
	}
	var conn struct {
		Nodes []liName `json:"nodes"`
	}
	err := json.Unmarshal(b, &conn)
	*l = conn.Nodes
	return err
}

type liIssue struct {
	ID            string    `json:"id"`
	Identifier    string    `json:"identifier"`
	Title         string    `json:"title"`
	Description   string    `json:"description"`
	URL           string    `json:"url"`
	PriorityLabel string    `json:"priorityLabel"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	Creator       *liName   `json:"creator"`
	Team          *liName   `json:"team"`
	Project       *liName   `json:"project"`
	State         *liName   `json:"state"`
	Assignee      *liName   `json:"assignee"`
	Labels        liLabels  `json:"labels"`
	History       struct {
		Nodes []struct {
			CreatedAt  time.Time `json:"createdAt"`
			Actor      *liName   `json:"actor"`
			ToState    *liName   `json:"toState"`
			ToAssignee *liName   `json:"toAssignee"`
		} `json:"nodes"`
	} `json:"history"`
}

type liComment struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
	User      *liName   `json:"user"`
	Issue     *liIssue  `json:"issue"`
}

func (i *liIssue) event(name, actor string, at time.Time) Event {
	e := Event{Source: Linear, Name: name, At: at, Actor: actor, URL: i.URL, Text: i.Description,
		Title: strings.TrimSpace(i.Identifier + " " + i.Title),
		Fields: fields("project", i.Project.name(), "state", i.State.name(), "assignee", i.Assignee.name(),
			"priority", i.PriorityLabel, "title", i.Title, "text", i.Description)}
	if i.Team != nil {
		// A team can be named by its key or its name.
		for _, v := range []string{i.Team.Key, i.Team.Name} {
			if v != "" {
				e.Fields["team"] = append(e.Fields["team"], v)
			}
		}
	}
	for _, l := range i.Labels {
		e.Fields["label"] = append(e.Fields["label"], l.Name)
	}
	at = at.UTC().Truncate(time.Second)
	switch name {
	case "issue.created":
		e.Key = "linear:" + i.ID + ":created"
	default:
		to := i.State.name()
		if name == "issue.assigned" {
			to = i.Assignee.name()
		}
		key := func(at int64) string { return fmt.Sprintf("linear:%s:%s:%s:%d", i.ID, name, to, at) }
		e.Key = key(at.Unix())
		for _, d := range []int64{-2, -1, 1, 2} {
			e.Alt = append(e.Alt, key(at.Unix()+d))
		}
	}
	return e
}

func (c *liComment) event() Event {
	i := c.Issue
	if i == nil {
		i = &liIssue{}
	}
	e := i.event("comment.created", c.User.name(), c.CreatedAt)
	e.Key, e.URL, e.Text = "linear:comment:"+c.ID, c.URL, c.Body
	e.Fields["text"] = []string{c.Body}
	return e
}

// FromLinearWebhook reads a delivery. One update can be several events (a
// new state and a new assignee); none when it is nothing of the catalog.
func FromLinearWebhook(body []byte) ([]Event, error) {
	var p struct {
		Action      string                     `json:"action"`
		Type        string                     `json:"type"`
		Actor       *liName                    `json:"actor"`
		CreatedAt   time.Time                  `json:"createdAt"`
		URL         string                     `json:"url"`
		Data        json.RawMessage            `json:"data"`
		UpdatedFrom map[string]json.RawMessage `json:"updatedFrom"`
	}
	bad := func(err error) ([]Event, error) {
		return nil, fmt.Errorf("the Linear delivery cannot be read: %w", err)
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return bad(err)
	}
	switch {
	case p.Type == "Comment" && p.Action == "create":
		var c liComment
		if err := json.Unmarshal(p.Data, &c); err != nil {
			return bad(err)
		}
		if c.Issue == nil {
			return nil, nil // a comment on a project or document
		}
		if c.URL == "" {
			c.URL = p.URL
		}
		if c.User == nil {
			c.User = p.Actor
		}
		return []Event{c.event()}, nil
	case p.Type == "Issue" && (p.Action == "create" || p.Action == "update"):
		var i liIssue
		if err := json.Unmarshal(p.Data, &i); err != nil {
			return bad(err)
		}
		if i.URL == "" {
			i.URL = p.URL
		}
		if p.Action == "create" {
			return []Event{i.event("issue.created", p.Actor.name(), i.CreatedAt)}, nil
		}
		var out []Event
		if _, ok := p.UpdatedFrom["stateId"]; ok {
			out = append(out, i.event("issue.state_changed", p.Actor.name(), p.CreatedAt))
		}
		if _, ok := p.UpdatedFrom["assigneeId"]; ok && i.Assignee != nil {
			out = append(out, i.event("issue.assigned", p.Actor.name(), p.CreatedAt))
		}
		return out, nil
	}
	return nil, nil
}

// LinearQuery asks for what changed since $since (GraphQL). One request does
// for a check, unless more happened than fits on a page.
const LinearQuery = `query AcornEvents($since: DateTimeOrDuration!, $issues: String, $comments: String, $moreIssues: Boolean!, $moreComments: Boolean!) {
  issues(first: 50, after: $issues, orderBy: updatedAt, filter: {updatedAt: {gte: $since}}) @include(if: $moreIssues) { pageInfo { hasNextPage endCursor } nodes { ...issue
    history(first: 20) { nodes { createdAt actor { name } toState { name } toAssignee { name } } } } }
  comments(first: 50, after: $comments, orderBy: createdAt, filter: {createdAt: {gte: $since}}) @include(if: $moreComments) { pageInfo { hasNextPage endCursor } nodes { id body url createdAt user { name } issue { ...issue } } }
}
fragment issue on Issue { id identifier title description url priorityLabel createdAt updatedAt creator { name }
  team { key name } project { name } state { name } assignee { name } labels { nodes { name } } }`

// liPage says whether a list goes on.
type liPage struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

// FromLinearAnswer reads the answer to LinearQuery: what happened at since
// or later, oldest first.
func FromLinearAnswer(body []byte, since time.Time) ([]Event, error) {
	var res struct {
		Data struct {
			Issues struct {
				Nodes []liIssue `json:"nodes"`
			} `json:"issues"`
			Comments struct {
				Nodes []liComment `json:"nodes"`
			} `json:"comments"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("Linear sent an answer Acorn cannot read: %w", err)
	}
	var out []Event
	for _, i := range res.Data.Issues.Nodes {
		if !i.CreatedAt.Before(since) {
			out = append(out, i.event("issue.created", i.Creator.name(), i.CreatedAt))
		}
		for _, h := range i.History.Nodes {
			if h.CreatedAt.Before(since) {
				continue
			}
			// The issue as it was after this change, as far as it matters.
			if h.ToState != nil {
				was := i
				was.State = h.ToState
				out = append(out, was.event("issue.state_changed", h.Actor.name(), h.CreatedAt))
			}
			if h.ToAssignee != nil {
				was := i
				was.Assignee = h.ToAssignee
				out = append(out, was.event("issue.assigned", h.Actor.name(), h.CreatedAt))
			}
		}
	}
	for _, c := range res.Data.Comments.Nodes {
		if c.Issue != nil {
			out = append(out, c.event())
		}
	}
	slices.SortStableFunc(out, func(x, y Event) int { return x.At.Compare(y.At) })
	return out, nil
}
