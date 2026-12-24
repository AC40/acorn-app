package appevents

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

func names(es []Event) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Name)
	}
	return strings.Join(out, " ")
}

func TestVerifyLinear(t *testing.T) {
	now := time.UnixMilli(1676056940508)
	body := []byte(`{"webhookTimestamp":1676056940508}`)
	sig := hex.EncodeToString(mac("s", body))
	if !VerifyLinear("s", sig, body, now.Add(time.Second)) {
		t.Error("the right signature was refused")
	}
	if VerifyLinear("s", sig, body, now.Add(time.Hour)) {
		t.Error("an old delivery was accepted")
	}
	if VerifyLinear("", hex.EncodeToString(mac("", body)), body, now) || VerifyLinear("x", sig, body, now) || VerifyLinear("s", "", body, now) {
		t.Error("a wrong signature was accepted")
	}
}

const liData = `"id":"i1","identifier":"ENG-1","title":"Crash","description":"It breaks","url":"https://linear.app/x/issue/ENG-1","priorityLabel":"Urgent",
	"createdAt":"2026-01-02T03:00:00Z","updatedAt":"2026-01-02T04:00:00Z","team":{"key":"ENG","name":"Engineering"},"state":{"name":"In Review"},"assignee":{"name":"Anna"}`

func TestLinearWebhook(t *testing.T) {
	issue := `{` + liData + `,"labels":[{"name":"Bug"}]}`
	for body, want := range map[string]string{
		`{"action":"create","type":"Issue","data":` + issue + `}`:                                                              "issue.created",
		`{"action":"update","type":"Issue","updatedFrom":{"stateId":"a","assigneeId":null},"data":` + issue + `}`:              "issue.state_changed issue.assigned",
		`{"action":"update","type":"Issue","updatedFrom":{"title":"old"},"data":` + issue + `}`:                                "",
		`{"action":"create","type":"Comment","actor":{"name":"Bob"},"data":{"id":"c1","body":"hi @me","issue":` + issue + `}}`: "comment.created",
		`{"action":"create","type":"Comment","data":{"id":"c1","body":"on a project"}}`:                                        "",
		`{"action":"remove","type":"Issue","data":` + issue + `}`:                                                              "",
	} {
		es, err := FromLinearWebhook([]byte(body))
		if err != nil || names(es) != want {
			t.Errorf("want %q: %q %v", want, names(es), err)
		}
		for _, e := range es {
			if !e.Matches(nil, []Filter{{Field: "team", Values: []string{"engineering"}}, {Field: "label", Values: []string{"bug"}}}) || e.Title != "ENG-1 Crash" {
				t.Errorf("%+v", e)
			}
		}
	}
}

func TestLinearAnswer(t *testing.T) {
	body := fmt.Sprintf(`{"data":{"issues":{"nodes":[{%s,"labels":{"nodes":[{"name":"Bug"}]},"history":{"nodes":[
		{"createdAt":"2026-01-02T03:30:00Z","actor":{"name":"Bob"},"toState":{"name":"Todo"}},
		{"createdAt":"2026-01-02T04:00:00Z","toState":{"name":"In Review"}},
		{"createdAt":"2026-01-01T00:00:00Z","toState":{"name":"Triage"}}]}}]},
		"comments":{"nodes":[{"id":"c1","body":"hi","createdAt":"2026-01-02T03:45:00Z","user":{"name":"Bob"},"issue":{%s}}]}}}`, liData, liData)
	es, err := FromLinearAnswer([]byte(body), time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	if err != nil || names(es) != "issue.created issue.state_changed comment.created issue.state_changed" {
		t.Fatalf("%q %v", names(es), err)
	}
	if es[1].Fields["state"][0] != "Todo" || es[3].Fields["state"][0] != "In Review" {
		t.Error("a change has the state of today, not its own")
	}
	if _, err := FromLinearAnswer([]byte(`{"errors":[{"message":"Authentication required"}]}`), time.Time{}); err == nil || !strings.Contains(err.Error(), "Authentication required") {
		t.Errorf("error %v", err)
	}
}
