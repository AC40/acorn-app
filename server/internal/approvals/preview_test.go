package approvals

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestPreviewRule(t *testing.T) {
	svc, st, b := newService(t)
	ctx := context.Background()
	now := domain.Now()
	other := domain.Bot{ID: domain.NewID(), Handle: "y", Name: "Y", ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := st.CreateBot(ctx, other); err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	card := func(r Request, age time.Duration) {
		t.Helper()
		ar := svc.newRequest(ctx, r, now.Add(-age))
		ar.State = domain.ApprovalAllowed
		if err := st.CreateApprovalRequest(ctx, ar); err != nil {
			t.Fatal(err)
		}
	}
	req := func(kind, preview string) Request {
		return Request{BotID: b.ID, Kind: kind, Title: "x", Preview: preview}
	}
	card(req("execute", "git push origin main"), day)
	card(req("execute", "git push origin old"), 31*day)
	card(req("execute", "git push x; rm -rf ~"), day)
	elsewhere := req("execute", "git push other")
	elsewhere.BotID = other.ID
	card(elsewhere, day)
	card(Request{BotID: b.ID, Kind: KindApple, Server: "acorn", Tool: "message_send", Class: classAsUser, Preview: "hi"}, day)
	svc.record(ctx, req("execute", "git push by-preset"), domain.ActionAllow, domain.ByPreset, presetBecause(domain.PresetBalanced, Request{}), nil, nil)
	svc.record(ctx, req("execute", "git push "+strings.Repeat("x", 5000)), domain.ActionDeny, domain.ByPreset, presetBecause(domain.PresetBalanced, Request{}), nil, nil)

	preview := func(bot *string, m domain.RuleMatch, action domain.RuleAction) domain.RulePreview {
		t.Helper()
		p, err := svc.PreviewRule(ctx, domain.ApprovalRuleInput{BotID: domain.Optional[string]{Set: true, Value: domain.Deref(bot)}, Match: &m, Action: &action})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	push := domain.RuleMatch{Kind: "execute", Pattern: "git push *"}
	// The chained command is not covered by an allow rule, but by a deny rule.
	p := preview(&b.ID, push, domain.ActionAllow)
	if p.Matched != 2 || len(p.Requests) != 2 || p.Requests[0].Preview != "git push by-preset" || p.Requests[0].Asked || !p.Requests[1].Asked || p.Unclear != 1 || p.Unlisted {
		t.Fatalf("%+v", p)
	}
	if p := preview(&b.ID, push, domain.ActionDeny); p.Matched != 3 {
		t.Fatalf("deny: %+v", p)
	}
	if p := preview(nil, push, domain.ActionAllow); p.Matched != 3 {
		t.Fatalf("all bots: %+v", p)
	}
	// Without a pattern the long command counts, too, and reading is not listed.
	if p := preview(&b.ID, domain.RuleMatch{}, domain.ActionAllow); p.Matched != 4 || p.Unclear != 0 || !p.Unlisted {
		t.Fatalf("everything: %+v", p)
	}
	// No rule lets a message go out, but one can stop it.
	msg := domain.RuleMatch{Kind: KindApple, Tool: "message_*"}
	if a, d := preview(nil, msg, domain.ActionAllow), preview(nil, msg, domain.ActionDeny); a.Matched != 0 || d.Matched != 1 {
		t.Fatalf("message: %+v %+v", a, d)
	}
	// The same for the card of an old version, which kept no class.
	card(Request{BotID: b.ID, Kind: KindApple, Server: "acorn", Tool: "message_send", Preview: "old", Options: personOptions()}, day)
	if a, d := preview(nil, msg, domain.ActionAllow), preview(nil, msg, domain.ActionDeny); a.Matched != 0 || d.Matched != 2 {
		t.Fatalf("message without a class: %+v %+v", a, d)
	}
	if rs, _ := st.Rules(ctx); len(rs) != 0 {
		t.Fatal("the preview made a rule")
	}
	secret := domain.AutoDecision{Kind: KindSecret, Preview: domain.Ptr("x")}
	if keptWhole(secret) {
		t.Fatal("a secret without its names is not whole")
	}
	if secret.Input = json.RawMessage(`{"names":["A"]}`); !keptWhole(secret) {
		t.Fatal("this one is")
	}
}

// Cards and decisions are two lists, and the newest of both together show.
func TestPreviewShowsTheNewestOfAll(t *testing.T) {
	svc, st, b := newService(t)
	ctx := context.Background()
	now := domain.Now()
	for i := range previewList + 5 {
		ar := svc.newRequest(ctx, Request{BotID: b.ID, Kind: KindExecute, Preview: "ls old"}, now.Add(-20*24*time.Hour-time.Duration(i)*time.Minute))
		if err := st.CreateApprovalRequest(ctx, ar); err != nil {
			t.Fatal(err)
		}
	}
	svc.record(ctx, Request{BotID: b.ID, Kind: KindExecute, Preview: "ls today"}, domain.ActionAllow, domain.ByPreset, presetBecause(domain.PresetBalanced, Request{}), nil, nil)
	p, err := svc.PreviewRule(ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{Kind: KindExecute}, Action: domain.Ptr(domain.ActionDeny)})
	if err != nil {
		t.Fatal(err)
	}
	if p.Matched != previewList+6 || len(p.Requests) != previewList || p.Requests[0].Preview != "ls today" {
		t.Errorf("%d matched, %d shown, first %q", p.Matched, len(p.Requests), p.Requests[0].Preview)
	}
}

func TestPreviewLeavesOutWhatNoRuleDecides(t *testing.T) {
	svc, st, b := newService(t)
	ctx := context.Background()
	for _, r := range []Request{SiteRequest(b.ID, "", "a.example", ""), {BotID: b.ID, Kind: KindQuestion, Title: "Which?"}, {BotID: b.ID, Kind: KindSecretRequest, Title: "Key"}} {
		if err := st.CreateApprovalRequest(ctx, svc.newRequest(ctx, r, domain.Now())); err != nil {
			t.Fatal(err)
		}
	}
	p, err := svc.PreviewRule(ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{}, Action: domain.Ptr(domain.ActionDeny)})
	if err != nil || p.Matched != 0 {
		t.Errorf("%+v %v", p, err)
	}
}
