package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

func (h *harness) pendingApproval() domain.ApprovalRequest {
	h.t.Helper()
	var ps []domain.ApprovalRequest
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if h.do("GET", "/api/approvals?state=pending", nil, 200, &ps); len(ps) == 1 {
			return ps[0]
		}
	}
	h.t.Fatalf("%d pending approvals, want 1", len(ps))
	return domain.ApprovalRequest{}
}

func TestApprovalSettings(t *testing.T) {
	h := newHarness(t, nil)
	var s domain.ApprovalSettings
	h.do("GET", "/api/approval-settings", nil, 200, &s)
	if s.WaitSeconds != 1800 {
		t.Fatalf("%+v", s)
	}
	h.do("PATCH", "/api/approval-settings", map[string]any{"waitSeconds": 7}, 400, nil)
	h.do("PATCH", "/api/approval-settings", map[string]any{}, 200, &s)
	h.do("PATCH", "/api/approval-settings", map[string]any{"waitSeconds": 0}, 200, &s)
	if h.do("GET", "/api/approval-settings", nil, 200, &s); s.WaitSeconds != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestDecideWithScopeAndNote(t *testing.T) {
	h := newHarness(t, fakeruntime.ToolWithPermission(runtime.ToolCall{ID: "t1", Title: "Run", Kind: "execute",
		Input: json.RawMessage(`{"command":"git push origin main","description":"Publish the fix"}`)}))
	b := h.createBot("Git", map[string]any{"approvalPreset": "careful"})
	send := func() { h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "go"}, 201, nil) }
	send()
	r := h.pendingApproval()
	if r.Summary == "" || r.Reason != "Publish the fix" || r.Because == nil || r.Because.Kind != domain.BecausePreset || r.ExpiresAt == nil {
		t.Fatalf("card %+v", r.ApprovalDetails)
	}
	path := "/api/approvals/" + r.ID
	h.do("POST", path, map[string]any{"decision": "allow_always", "scope": map[string]any{"choice": "everything"}}, 400, nil)
	h.do("POST", path+"/again", nil, 409, nil)
	h.do("POST", path+"/secret", map[string]any{"value": "x"}, 400, nil)
	h.do("POST", path, map[string]any{"decision": "allow_once", "email": map[string]any{"to": []string{"a@x.org"}, "subject": "s", "text": "t"}}, 400, nil)
	h.do("POST", path, map[string]any{"decision": "allow_always", "scope": map[string]any{"choice": "prefix"}}, 200, nil)
	var rules []domain.ApprovalRule
	h.do("GET", "/api/approval-rules", nil, 200, &rules)
	if len(rules) != 1 || rules[0].Match.Pattern != "git push *" {
		t.Fatalf("%+v", rules)
	}
}

// An old client does not know "exact": when it sends a rule back, the rule
// must not turn into a wildcard pattern.
func TestOldClientKeepsExactRule(t *testing.T) {
	h := newHarness(t, nil)
	var r domain.ApprovalRule
	h.do("POST", "/api/approval-rules", map[string]any{"match": map[string]any{"kind": "execute", "pattern": "cat *.tmp", "exact": true}, "action": "allow"}, 201, &r)
	h.do("PATCH", "/api/approval-rules/"+r.ID, map[string]any{"match": map[string]any{"kind": "execute", "pattern": "cat *.tmp"}, "description": "x"}, 200, &r)
	if !r.Match.Exact {
		t.Fatal("the rule got wider")
	}
	h.do("PATCH", "/api/approval-rules/"+r.ID, map[string]any{"match": map[string]any{"kind": "execute", "pattern": "cat *"}}, 200, nil)
	if got, _ := h.app.Store.Rule(context.Background(), r.ID); got.Match.Exact || got.Match.Pattern != "cat *" {
		t.Fatal("a new pattern typed by the user must work as a pattern")
	}
}

func TestSecretRequestOverHTTP(t *testing.T) {
	const value = "s3cr3t-value-42"
	h := newHarness(t, nil)
	b := h.createBot("Needs", map[string]any{"secretIds": []string{}})
	since := h.app.Bus.Seq()
	ask := func(replace bool) (<-chan approvals.Decision, domain.ApprovalRequest) {
		ch := make(chan approvals.Decision, 1)
		go func() {
			ch <- h.app.Approvals.Ask(context.Background(), approvals.Request{BotID: b.ID, Kind: approvals.KindSecretRequest, Server: "acorn",
				Tool: "secret_request", Title: "Give the secret GH_TOKEN", Reason: "To read the repo",
				SecretRequest: &domain.SecretAsk{Name: "GH_TOKEN", Label: "GitHub token", Replaces: replace}})
		}()
		return ch, h.pendingApproval()
	}
	ch, r := ask(false)
	path := "/api/approvals/" + r.ID
	var e struct {
		Error struct{ Code string } `json:"error"`
	}
	if h.do("POST", path, map[string]any{"decision": "allow_once"}, 400, &e); e.Error.Code != "needs_secret" {
		t.Fatalf("%+v", e)
	}
	h.do("POST", path+"/secret", map[string]any{"value": " \n"}, 400, nil)
	raw := string(h.do("POST", path+"/secret", map[string]any{"value": value + "\n"}, 200, nil))
	d := <-ch
	if !d.Allowed || strings.Contains(raw, value) || strings.Contains(string(domain.MustJSON(d)), value) {
		t.Fatalf("decision %+v, body %s", d, raw)
	}
	// Only the bot that asked can use it, also when its list was limited.
	ctx := context.Background()
	x, err := h.app.Store.Secret(ctx, "GH_TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	bot, _ := h.app.Store.Bot(ctx, b.ID)
	if len(x.BotIDs) != 1 || x.BotIDs[0] != b.ID || !domain.SecretAllowed(x, bot) || x.Label != "GitHub token" {
		t.Fatalf("secret %+v bot %v", x, bot.SecretIDs)
	}
	if v, _ := h.app.Store.SecretValue(ctx, "GH_TOKEN", time.Time{}); v != value {
		t.Fatalf("stored %q", v)
	}
	// The value is nowhere a client or a model can read it.
	for _, p := range []string{"/api/approvals", "/api/threads/" + b.ThreadID + "/items", "/api/secrets", "/api/bots"} {
		if strings.Contains(string(h.do("GET", p, nil, 200, nil)), value) {
			t.Fatalf("the value is in %s", p)
		}
	}
	sub, replay, _, ok := h.app.Bus.Subscribe(since, 10)
	if !ok || len(replay) == 0 {
		t.Fatal("no events to look at")
	}
	sub.Close()
	for _, ev := range replay {
		if strings.Contains(string(domain.MustJSON(ev)), value) {
			t.Fatalf("the value is in the event %s", ev.Type)
		}
	}
	h.do("POST", path+"/secret", map[string]any{"value": "again"}, 409, nil)

	// A card that did not speak of replacing must not replace.
	ch, r = ask(false)
	h.do("POST", "/api/approvals/"+r.ID+"/secret", map[string]any{"value": "other"}, 409, nil)
	if v, _ := h.app.Store.SecretValue(ctx, "GH_TOKEN", time.Time{}); v != value {
		t.Fatal("replaced without saying so")
	}
	h.do("POST", "/api/approvals/"+r.ID, map[string]any{"decision": "deny", "note": "later"}, 200, nil)
	if d := <-ch; d.Allowed || d.Answer != "later" {
		t.Fatalf("%+v", d)
	}
	ch, r = ask(true)
	h.do("POST", "/api/approvals/"+r.ID+"/secret", map[string]any{"value": "new-value"}, 200, nil)
	<-ch
	if v, _ := h.app.Store.SecretValue(ctx, "GH_TOKEN", time.Time{}); v != "new-value" {
		t.Fatal("not replaced")
	}
}

func TestAskAgain(t *testing.T) {
	h := newHarness(t, fakeruntime.ToolWithPermission(runtime.ToolCall{ID: "t1", Title: "Run", Kind: "execute",
		Input: json.RawMessage(`{"command":"make release"}`)}))
	b := h.createBot("Rel", map[string]any{"approvalPreset": "careful"})
	h.app.Approvals.DefaultTimeout = 150 * time.Millisecond
	h.do("POST", "/api/threads/"+b.ThreadID+"/messages", map[string]any{"text": "go"}, 201, nil)
	h.waitItems(b.ThreadID, hasKind(domain.KindTurnSummary, 1))
	var all []domain.ApprovalRequest
	h.do("GET", "/api/approvals", nil, 200, &all)
	if len(all) != 1 || all[0].State != domain.ApprovalExpired {
		t.Fatalf("%+v", all)
	}
	h.app.Approvals.DefaultTimeout = time.Minute
	var r domain.ApprovalRequest
	h.do("POST", "/api/approvals/"+all[0].ID+"/again", nil, 200, &r)
	if r.AskedAgainAt == nil {
		t.Fatal("not marked")
	}
	h.do("POST", "/api/approvals/"+all[0].ID+"/again", nil, 409, nil) // once
	again := h.pendingApproval()
	if again.ID == all[0].ID || domain.Deref(again.Preview) != "make release" {
		t.Fatalf("%+v", again)
	}
	items := h.waitItems(b.ThreadID, hasKind(domain.KindUserMessage, 2))
	found := false
	for _, it := range items {
		if it.Kind == domain.KindUserMessage && strings.Contains(domain.Deref(it.Text), "try this again") && strings.Contains(domain.Deref(it.Text), "make release") {
			found = true
		}
	}
	if !found {
		t.Fatal("the bot did not get the request back")
	}
	h.do("POST", "/api/approvals/"+again.ID, map[string]any{"decision": "deny"}, 200, nil)
	h.do("POST", "/api/approvals/nope/again", nil, 404, nil)
}
