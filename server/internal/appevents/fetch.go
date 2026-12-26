package appevents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors the user can do something about.
var (
	ErrSignIn = errors.New("the sign-in is not accepted")
	ErrGone   = errors.New("not found, or this sign-in may not see it")
)

// LimitError says that the app wants fewer requests.
type LimitError struct{ Until time.Time }

func (e *LimitError) Error() string {
	return "too many requests; the app allows more at " + e.Until.UTC().Format("15:04 UTC")
}

const maxAnswer = 8 << 20

// Client asks the APIs of GitHub and Linear. It is safe for several
// goroutines.
type Client struct {
	HTTP *http.Client
	// Addresses, for tests. Empty means the real ones.
	GitHubURL, LinearURL string
	Now                  func() time.Time

	mu    sync.Mutex
	pages map[string]page // GitHub answers, by address and token
}

type page struct {
	etag string
	body []byte
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// ParseRepo takes "owner/name" or an address of a repository.
func ParseRepo(s string) (string, error) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "/")
	if i := strings.Index(s, "github.com"); i >= 0 {
		s = strings.TrimLeft(s[i+len("github.com"):], ":/")
		if p := strings.Split(s, "/"); len(p) > 2 {
			s = p[0] + "/" + p[1]
		}
	}
	s = strings.TrimSuffix(s, ".git")
	if !repoName.MatchString(s) || strings.Contains(s, "..") {
		return "", fmt.Errorf("%q is not a repository; write it as owner/name", s)
	}
	return s, nil
}

// GitHub returns what happened lately in a repository, oldest first; names
// says which events matter, so that only the needed lists are read.
func (c *Client) GitHub(ctx context.Context, token, repo string, names []string) ([]Event, error) {
	repo, err := ParseRepo(repo)
	if err != nil {
		return nil, err
	}
	any := func(prefixes ...string) bool {
		return len(names) == 0 || slices.ContainsFunc(names, func(n string) bool {
			return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(n, p) })
		})
	}
	a := GitHubAnswers{Repo: repo}
	base := "/repos/" + repo
	for _, part := range []struct {
		need bool
		path string
		to   *[]byte
	}{
		{any("issue.opened", "issue.closed", "comment.", "review.", "release."), "/events?per_page=100", &a.Events},
		{any("pull_request.", "review."), "/pulls?state=all&sort=updated&direction=desc&per_page=100", &a.Pulls},
		{any("issue.labeled", "issue.assigned", "pull_request.review_requested"), "/issues/events?per_page=100", &a.Changes},
		{any("checks."), "/actions/runs?status=completed&per_page=50", &a.Runs},
	} {
		if !part.need {
			continue
		}
		if *part.to, err = c.githubGet(ctx, token, base+part.path); err != nil {
			return nil, fmt.Errorf("GitHub, %s: %w", repo, err)
		}
	}
	return a.Read()
}

// githubGet reads a page. An unchanged page costs nothing of the limit.
func (c *Client) githubGet(ctx context.Context, token, path string) ([]byte, error) {
	base := c.GitHubURL
	if base == "" {
		base = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "Acorn")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	id := token + "\n" + path
	c.mu.Lock()
	old, have := c.pages[id]
	c.mu.Unlock()
	if have {
		req.Header.Set("If-None-Match", old.etag)
	}
	res, body, err := c.do(req)
	if err != nil {
		return nil, err
	}
	switch {
	case res.StatusCode == http.StatusNotModified && have:
		return old.body, nil
	case res.StatusCode == http.StatusOK:
		if tag := res.Header.Get("ETag"); tag != "" {
			c.mu.Lock()
			if c.pages == nil || len(c.pages) > 200 {
				c.pages = map[string]page{}
			}
			c.pages[id] = page{tag, body}
			c.mu.Unlock()
		}
		return body, nil
	case res.StatusCode == http.StatusUnauthorized:
		return nil, ErrSignIn
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests:
		if t, ok := c.limit(res); ok {
			return nil, &LimitError{t}
		}
		return nil, fmt.Errorf("%w: %s", ErrGone, apiMessage(body))
	case res.StatusCode == http.StatusNotFound:
		return nil, ErrGone
	}
	return nil, fmt.Errorf("answer %d: %s", res.StatusCode, apiMessage(body))
}

// Linear returns what happened in a workspace since a time, oldest first.
func (c *Client) Linear(ctx context.Context, key string, since time.Time) ([]Event, error) {
	var out []Event
	vars := map[string]any{"since": since.UTC().Format(time.RFC3339), "moreIssues": true, "moreComments": true}
	for range maxLinearPages {
		body, err := c.linearAsk(ctx, key, LinearQuery, vars)
		if err != nil {
			return nil, err
		}
		list, err := FromLinearAnswer(body, since)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
		var p struct {
			Data struct {
				Issues, Comments struct {
					PageInfo liPage `json:"pageInfo"`
				}
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &p)
		is, cs := p.Data.Issues.PageInfo, p.Data.Comments.PageInfo
		if !is.HasNextPage && !cs.HasNextPage {
			break
		}
		vars["moreIssues"], vars["issues"] = is.HasNextPage, is.EndCursor
		vars["moreComments"], vars["comments"] = cs.HasNextPage, cs.EndCursor
	}
	slices.SortStableFunc(out, func(x, y Event) int { return x.At.Compare(y.At) })
	return out, nil
}

// maxLinearPages of 50 are read in one check.
const maxLinearPages = 20

func (c *Client) linearAsk(ctx context.Context, key, query string, vars any) ([]byte, error) {
	addr := c.LinearURL
	if addr == "" {
		addr = "https://api.linear.app/graphql"
	}
	raw, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, "POST", addr, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	// A personal key stands alone, a token of a sign-in needs "Bearer".
	if !strings.HasPrefix(key, "lin_api_") {
		key = "Bearer " + key
	}
	req.Header.Set("Authorization", key)
	res, body, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("Linear: %w", err)
	}
	// The codes count only in the list of errors: a text of an issue can hold
	// the same words.
	type liError struct {
		Message    string `json:"message"`
		Extensions struct {
			Code string `json:"code"`
		} `json:"extensions"`
	}
	var bad struct {
		Errors []liError `json:"errors"`
	}
	_ = json.Unmarshal(body, &bad) // what is no JSON has no codes, and the status tells
	has := func(code string) bool {
		return slices.ContainsFunc(bad.Errors, func(e liError) bool { return e.Extensions.Code == code })
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized || has("AUTHENTICATION_ERROR"):
		return nil, fmt.Errorf("Linear: %w", ErrSignIn)
	case res.StatusCode == http.StatusTooManyRequests || has("RATELIMITED"):
		t, ok := c.limit(res)
		if !ok {
			t = c.now().Add(10 * time.Minute)
		}
		return nil, fmt.Errorf("Linear: %w", &LimitError{t})
	case len(bad.Errors) > 0:
		return nil, fmt.Errorf("Linear: %s", bad.Errors[0].Message)
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("Linear: answer %d", res.StatusCode)
	}
	return body, nil
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) do(req *http.Request) (*http.Response, []byte, error) {
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the address says nothing to the user
		}
		return nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err == nil && len(body) > maxAnswer {
		err = errors.New("the answer is too large")
	}
	return res, body, err
}

// limit reads when requests are allowed again.
func (c *Client) limit(res *http.Response) (time.Time, bool) {
	if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil {
		return c.now().Add(time.Duration(n) * time.Second), true
	}
	if res.Header.Get("X-RateLimit-Remaining") == "0" {
		if n, err := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return time.Unix(n, 0), true
		}
	}
	return time.Time{}, false
}

func apiMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &m)
	if m.Message == "" {
		return "no reason given"
	}
	return m.Message
}

// GitHubUser returns the login of a token.
func (c *Client) GitHubUser(ctx context.Context, token string) (string, error) {
	body, err := c.githubGet(ctx, token, "/user")
	if err != nil {
		return "", fmt.Errorf("GitHub: %w", err)
	}
	var u ghUser
	if json.Unmarshal(body, &u) != nil || u.Login == "" {
		return "", errors.New("GitHub sent an answer Acorn cannot read")
	}
	return u.Login, nil
}

// GitHubRepos lists the repositories a token may see, the liveliest first.
func (c *Client) GitHubRepos(ctx context.Context, token string) ([]string, error) {
	body, err := c.githubGet(ctx, token, "/user/repos?sort=pushed&per_page=100")
	if err != nil {
		return nil, fmt.Errorf("GitHub: %w", err)
	}
	var list []struct {
		Name string `json:"full_name"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, unreadable(err)
	}
	out := []string{}
	for _, r := range list {
		out = append(out, r.Name)
	}
	return out, nil
}

// LinearInfo is what a Linear key belongs to.
type LinearInfo struct {
	User, Workspace string
	Teams, States   []string
}

// LinearInfo checks a key and returns names for the editor.
func (c *Client) LinearInfo(ctx context.Context, key string) (LinearInfo, error) {
	var info LinearInfo
	body, err := c.linearAsk(ctx, key, `{ viewer { name } organization { name } teams(first: 100) { nodes { key } } workflowStates(first: 250) { nodes { name } } }`, nil)
	if err != nil {
		return info, err
	}
	type names struct {
		Nodes []struct{ Key, Name string } `json:"nodes"`
	}
	var res struct {
		Data struct {
			Viewer, Organization liName
			Teams                names
			WorkflowStates       names
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return info, fmt.Errorf("Linear sent an answer Acorn cannot read: %w", err)
	}
	info.User, info.Workspace = res.Data.Viewer.Name, res.Data.Organization.Name
	for _, t := range res.Data.Teams.Nodes {
		info.Teams = append(info.Teams, t.Key)
	}
	for _, t := range res.Data.WorkflowStates.Nodes {
		if !slices.Contains(info.States, t.Name) {
			info.States = append(info.States, t.Name)
		}
	}
	return info, nil
}
