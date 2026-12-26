package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

type decisionPage struct {
	Decisions []domain.AutoDecision `json:"decisions"`
	Next      *string               `json:"next"`
}

func (h *harness) decisions(query string) decisionPage {
	h.t.Helper()
	var p decisionPage
	h.do("GET", "/api/decisions?"+query, nil, 200, &p)
	return p
}

func TestSafetySettings(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var s domain.SafetySettings
	h.do("GET", "/api/safety", nil, 200, &s)
	if s.Review != domain.ReviewDecide || !s.Strict || s.Brain != nil {
		t.Fatalf("defaults %+v", s)
	}
	h.do("PATCH", "/api/safety", map[string]any{"review": "sometimes"}, 400, nil)
	h.do("PATCH", "/api/safety", map[string]any{"brain": map[string]any{"kind": "acp", "agentId": "nobody"}}, 409, nil)
	h.do("PATCH", "/api/safety", map[string]any{"review": "suggest", "brain": map[string]any{"kind": "acp", "agentId": "fake"}}, 200, &s)
	h.do("PATCH", "/api/safety", map[string]any{"strict": false}, 200, &s)
	if s.Review != domain.ReviewSuggest || s.Strict || s.Brain == nil || s.Brain.AgentID != "fake" {
		t.Fatalf("%+v", s)
	}
	s = domain.SafetySettings{}
	if h.do("PATCH", "/api/safety", map[string]any{"brain": nil}, 200, &s); s.Brain != nil {
		t.Fatalf("the brain stayed: %+v", s)
	}
}

// A block, the list, a rule made from it, and the user's "allow anyway".
func TestDecisionsListRuleAndOverrule(t *testing.T) {
	t.Parallel()
	del := func(id, path string) runtime.ToolCall {
		in, _ := json.Marshal(map[string]string{"path": path})
		return runtime.ToolCall{ID: id, Title: "Delete " + path, Kind: "delete", Input: in}
	}
	script := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "notice from Acorn") {
			return fakeruntime.Echo(ctx, r, req)
		}
		for _, c := range []runtime.ToolCall{del("a", "/tmp/old.txt"), del("b", "/home/photos")} {
			if res, err := fakeruntime.ToolWithPermission(c)(ctx, r, req); err != nil {
				return res, err
			}
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
	h := newHarness(t, script)
	h.fake.Review = func(p string) string {
		if strings.Contains(p, "/home/photos") {
			return `{"decision":"deny","reason":"Nobody asked to delete the photos."}`
		}
		return `{"decision":"allow","reason":"The user asked for this."}`
	}
	b := h.createBot("Tidy", nil)
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "delete old.txt"}, 201, nil)
	h.until("both decisions", func() bool { return len(h.decisions("by=review").Decisions) == 2 })

	p := h.decisions("by=review&limit=1&botId=" + b.ID)
	if len(p.Decisions) != 1 || p.Next == nil || p.Decisions[0].Decision != domain.ActionDeny {
		t.Fatalf("%+v", p)
	}
	blocked := p.Decisions[0]
	p = h.decisions("by=review&limit=1&before=" + *p.Next)
	if len(p.Decisions) != 1 || p.Next != nil || p.Decisions[0].Decision != domain.ActionAllow {
		t.Fatalf("second page %+v", p)
	}
	if n := len(h.decisions("decision=deny").Decisions); n != 1 {
		t.Fatalf("%d blocked", n)
	}
	if n := len(h.decisions("q=photos").Decisions); n != 1 {
		t.Fatalf("%d found", n)
	}
	if n := len(h.decisions("botId=other").Decisions); n != 0 {
		t.Fatalf("%d of another bot", n)
	}
	h.do("GET", "/api/decisions?before=x", nil, 400, nil)
	h.do("GET", "/api/decisions/nope", nil, 404, nil)
	h.do("POST", "/api/decisions/nope/rule", map[string]any{"action": "allow"}, 404, nil)

	var one domain.AutoDecision
	h.do("GET", "/api/decisions/"+blocked.ID, nil, 200, &one)
	if len(one.RuleChoices) == 0 || one.RequestID == nil {
		t.Fatalf("%+v", one)
	}
	path := "/api/decisions/" + blocked.ID + "/rule"
	h.do("POST", path, map[string]any{"action": "maybe"}, 400, nil)
	h.do("POST", path, map[string]any{"action": "deny", "choice": "nothing"}, 409, nil)
	var rule domain.ApprovalRule
	h.do("POST", path, map[string]any{"action": "deny", "choice": one.RuleChoices[0].ID}, 201, &rule)
	if rule.Action != domain.ActionDeny || rule.BotID == nil || *rule.BotID != b.ID {
		t.Fatalf("rule %+v", rule)
	}
	h.do("GET", "/api/decisions/"+blocked.ID, nil, 200, &one)
	if one.MadeRule == nil || *one.MadeRule != rule.ID {
		t.Fatalf("the list does not know the rule: %+v", one)
	}

	h.do("POST", "/api/approvals/nope/overrule", nil, 409, nil)
	var ar domain.ApprovalRequest
	h.do("POST", "/api/approvals/"+*one.RequestID+"/overrule", nil, 200, &ar)
	if ar.State != domain.ApprovalAllowed || ar.OverruledBy != "Test Mac" {
		t.Fatalf("%+v", ar)
	}
	h.do("POST", "/api/approvals/"+*one.RequestID+"/overrule", nil, 409, nil)
	if h.do("GET", "/api/decisions/"+blocked.ID, nil, 200, &one); !one.Overruled {
		t.Fatal("the list still shows a block")
	}

	// Deleting the bot for good takes its list with it.
	h.do("DELETE", "/api/bots/"+b.ID, nil, 204, nil)
	h.do("DELETE", "/api/deleted/bot/"+b.ID, nil, 204, nil)
	if n := len(h.decisions("botId=" + b.ID).Decisions); n != 0 {
		t.Fatalf("%d decisions of a bot that is gone", n)
	}
}

// Without a usable answer of the reviewer a person decides, and with
// "suggest" its opinion only stands on the card.
func TestReviewerFailsOrSuggests(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.ToolWithPermission(runtime.ToolCall{ID: "t", Title: "Delete x", Kind: "delete", Input: json.RawMessage(`{"path":"/tmp/x"}`)}))
	answer := "I would rather not say."
	h.fake.Review = func(string) string { return answer }
	b := h.createBot("Tidy", nil)
	send := func() { h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "go"}, 201, nil) }
	send()
	r := h.pendingApproval()
	if r.Review == nil || !r.Review.Failed || r.Review.Decision != domain.ReviewAsk {
		t.Fatalf("%+v", r.Review)
	}
	h.do("POST", "/api/approvals/"+r.ID, map[string]any{"decision": "deny"}, 200, nil)

	h.do("PATCH", "/api/safety", map[string]any{"review": "suggest"}, 200, nil)
	answer = `{"decision":"allow","reason":"Harmless."}`
	h.until("the turn to end", func() bool { return h.app.Engine.StatusOf(b).State == domain.StateIdle })
	send()
	h.until("the opinion on the card", func() bool {
		r = h.pendingApproval()
		return r.Review != nil
	})
	if r.Review.Decision != domain.ReviewAllow || r.State != domain.ApprovalPending {
		t.Fatalf("%+v", r)
	}
	h.do("POST", "/api/approvals/"+r.ID, map[string]any{"decision": "allow_once"}, 200, nil)
}
