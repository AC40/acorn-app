package appevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMemoryTakesEachEventOnce(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ev := func(k string, at time.Time, after string) Event { return Event{Key: k, At: at, After: after} }
	var m Memory
	if got := m.Take([]Event{ev("a", t0.Add(-time.Hour), ""), ev("pr1", t0.Add(-time.Hour), "")}, t0); len(got) != 0 {
		t.Fatalf("the past started a run: %v", got)
	}
	list := []Event{ev("a", t0, ""), ev("b", t0.Add(time.Minute), ""), ev("b", t0.Add(time.Minute), ""),
		ev("old", t0.Add(-48*time.Hour), ""),
		ev("pr2", t0.Add(time.Minute), ""), ev("pr2-c1", t0.Add(time.Minute), "pr2"),
		ev("pr1-c2", t0.Add(time.Minute), "pr1")}
	got := m.Take(list, t0.Add(2*time.Minute))
	var keys []string
	for _, e := range got {
		keys = append(keys, e.Key)
	}
	if strings.Join(keys, " ") != "b pr2 pr1-c2" {
		t.Fatalf("took %v", keys)
	}
	if again := m.Take(list, t0.Add(3*time.Minute)); len(again) != 0 {
		t.Fatalf("again %v", again)
	}
	for i := range maxKeys + 10 {
		m.Take([]Event{ev(fmt.Sprint("n", i), t0.Add(time.Hour), "")}, t0)
	}
	if len(m.Keys) != maxKeys {
		t.Fatalf("%d keys", len(m.Keys))
	}
}

func TestGitHubClient(t *testing.T) {
	calls := map[string]int{}
	mode := ""
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls[r.URL.Path]++
		switch {
		case mode == "limit":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1800000000")
			w.WriteHeader(403)
		case r.Header.Get("Authorization") != "Bearer tok":
			w.WriteHeader(401)
		case r.URL.Path != "/repos/o/r/issues/events":
			w.WriteHeader(404)
		case r.Header.Get("If-None-Match") == `"1"`:
			calls["304"]++
			w.WriteHeader(304)
		default:
			w.Header().Set("ETag", `"1"`)
			fmt.Fprint(w, `[{"event":"labeled","actor":{"login":"ann"},"created_at":"2026-12-22T12:00:00Z","label":{"name":"bug"},"issue":{"number":7,"title":"Crash","html_url":"u","updated_at":"2026-12-22T13:00:00Z","user":{"login":"bob"}}},
				{"event":"review_requested","actor":{"login":"ann"},"created_at":"2026-12-22T12:01:00Z","requested_reviewer":{"login":"cy"},"issue":{"number":8,"title":"Fix","pull_request":{"url":"x"},"user":{"login":"bob"}}},
				{"event":"labeled","label":{"name":"bug"},"issue":{"number":8,"pull_request":{"url":"x"}}},
				{"event":"subscribed","issue":{"number":7}}]`)
		}
	}))
	defer s.Close()
	c, ctx := &Client{GitHubURL: s.URL}, context.Background()
	for range 2 {
		es, err := c.GitHub(ctx, "tok", "https://github.com/o/r.git", []string{"issue.labeled"})
		if err != nil || len(es) != 2 || es[0].Name != "issue.labeled" || es[0].At.Hour() != 12 || es[0].Actor != "ann" ||
			es[1].Name != "pull_request.review_requested" || es[1].Fields["reviewer"][0] != "cy" {
			t.Fatalf("%+v %v", es, err)
		}
	}
	if calls["304"] != 1 || calls["/repos/o/r/events"] != 0 {
		t.Fatalf("calls %v", calls)
	}
	if _, err := c.GitHub(ctx, "bad", "o/r", []string{"issue.labeled"}); !errors.Is(err, ErrSignIn) {
		t.Fatalf("sign-in: %v", err)
	}
	if _, err := c.GitHub(ctx, "tok", "o/other", []string{"issue.labeled"}); !errors.Is(err, ErrGone) {
		t.Fatalf("gone: %v", err)
	}
	mode = "limit"
	var le *LimitError
	if _, err := c.GitHub(ctx, "tok", "o/r", nil); !errors.As(err, &le) || le.Until.Unix() != 1800000000 {
		t.Fatalf("limit: %v", err)
	}
	for _, bad := range []string{"", "one", "a/b/c", "../x", "o/r?x=1"} {
		if _, err := ParseRepo(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestLinearClient(t *testing.T) {
	var auth, answer string
	code := 200
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.WriteHeader(code)
		fmt.Fprint(w, answer)
	}))
	defer s.Close()
	c, ctx := &Client{LinearURL: s.URL}, context.Background()
	answer = `{"data":{"issues":{"nodes":[]},"comments":{"nodes":[]}}}`
	if _, err := c.Linear(ctx, "lin_api_x", time.Now()); err != nil || auth != "lin_api_x" {
		t.Fatalf("%v %q", err, auth)
	}
	if _, _ = c.Linear(ctx, "tok", time.Now()); auth != "Bearer tok" {
		t.Fatalf("%q", auth)
	}
	code, answer = 401, `{"errors":[{"message":"no","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`
	if _, err := c.Linear(ctx, "x", time.Now()); !errors.Is(err, ErrSignIn) {
		t.Fatalf("sign-in: %v", err)
	}
	code, answer = 400, `{"errors":[{"message":"no","extensions":{"code":"RATELIMITED"}}]}`
	var le *LimitError
	if _, err := c.Linear(ctx, "x", time.Now()); !errors.As(err, &le) {
		t.Fatalf("limit: %v", err)
	}
	code, answer = 200, `{"data":{"issues":{"nodes":[{"id":"i","title":"Login fails","description":"The log says AUTHENTICATION_ERROR, then \"RATELIMITED\" and [\"RATELIMITED\"]","createdAt":"2026-01-02T03:00:00Z"}]},
		"comments":{"nodes":[{"id":"c","body":"RATELIMITED","createdAt":"2026-01-02T03:00:00Z","issue":{"id":"i"}}]}}}`
	if es, err := c.Linear(ctx, "x", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil || names(es) != "issue.created comment.created" {
		t.Fatalf("an issue about an error: %q %v", names(es), err)
	}
	code, answer = 200, `{"errors":[{"message":"Field \"x\" is not known"}]}`
	if _, err := c.Linear(ctx, "x", time.Now()); err == nil || !strings.Contains(err.Error(), `Field "x" is not known`) {
		t.Fatalf("a refused question: %v", err)
	}
	code, answer = 502, `<html>Bad gateway</html>`
	if _, err := c.Linear(ctx, "x", time.Now()); err == nil || !strings.Contains(err.Error(), "answer 502") {
		t.Fatalf("no answer of Linear: %v", err)
	}
}

func TestLinearPages(t *testing.T) {
	var asked []map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Variables map[string]any }
		_ = json.NewDecoder(r.Body).Decode(&q)
		asked = append(asked, q.Variables)
		n := len(asked)
		comments := fmt.Sprintf(`,"comments":{"pageInfo":{"hasNextPage":%t,"endCursor":"c%d"},"nodes":[{"id":"k%d","body":"hi","createdAt":"2026-01-02T03:0%d:00Z","issue":{"id":"i"}}]}`, n < 3, n, n, 9-n)
		issues := ""
		if q.Variables["moreIssues"] == true {
			issues = `"issues":{"pageInfo":{"hasNextPage":false,"endCursor":"i1"},"nodes":[{"id":"i","createdAt":"2026-01-02T03:00:00Z"}]}`
		} else {
			comments = comments[1:]
		}
		fmt.Fprintf(w, `{"data":{%s%s}}`, issues, comments)
	}))
	defer s.Close()
	es, err := (&Client{LinearURL: s.URL}).Linear(context.Background(), "x", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(es) != 4 || len(asked) != 3 {
		t.Fatalf("%d events, %d questions, %v", len(es), len(asked), err)
	}
	if asked[1]["moreIssues"] != false || asked[1]["comments"] != "c1" || asked[2]["comments"] != "c2" {
		t.Errorf("%v", asked)
	}
	for i := 1; i < len(es); i++ {
		if es[i].At.Before(es[i-1].At) {
			t.Error("not by time")
		}
	}
}

func TestRealGitHub(t *testing.T) {
	repo := os.Getenv("ACORN_REAL_GITHUB")
	if repo == "" {
		t.Skip("set ACORN_REAL_GITHUB to read a real repository")
	}
	es, err := new(Client).GitHub(context.Background(), "", repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	n, keys := map[string]int{}, map[string]bool{}
	for _, e := range es {
		n[e.Name]++
		if e.Title == "" || e.URL == "" || e.At.IsZero() || keys[e.Key] {
			t.Errorf("incomplete or double: %s %s %q", e.Name, e.Key, e.Title)
		}
		keys[e.Key] = true
	}
	t.Log(len(es), n)
}

func TestAnEventThatIsStillListedIsNotForgotten(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var m Memory
	m.Take(nil, t0)
	list := make([]Event, maxKeys+10)
	for i := range list {
		list[i] = Event{Key: fmt.Sprint("n", i), At: t0}
	}
	if got := m.Take(list, t0); len(got) != len(list) {
		t.Fatalf("took %d", len(got))
	}
	if again := m.Take(list, t0); len(again) != 0 {
		t.Fatalf("%d events came twice", len(again))
	}
}
