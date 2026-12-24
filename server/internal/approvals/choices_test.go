package approvals

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func stored(req Request) domain.ApprovalRequest {
	return domain.ApprovalRequest{ID: "R", BotID: "B1", Kind: req.Kind, Server: req.Server, Tool: req.Tool, Title: req.Title,
		Input: req.Input, Preview: domain.StrPtr(req.Preview), Options: DefaultOptions(), State: domain.ApprovalPending}
}

func execReq(cmd string) Request {
	return Request{BotID: "B1", Kind: "execute", Title: "Run " + cmd, Preview: cmd, Input: domain.MustJSON(map[string]string{"command": cmd})}
}

func ids(cs []choice) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return strings.Join(out, " ")
}

const home = "/srv/acorn/bots/ada/home"

var choiceCases = []struct {
	name string
	req  Request
	want string // offered choices, narrow to wide
	std  string // what an old client makes
}{
	{"command with subcommand", execReq("git push origin main"), "exact prefix kind", "exact"},
	{"command without arguments", execReq("ls"), "exact kind", "exact"},
	{"plain git", execReq("git status"), "exact kind", "exact"},
	{"wildcard in a command", execReq("cat *.tmp"), "exact prefix kind", "exact"},
	{"rm has no prefix rule", execReq("rm -rf build"), "exact kind", "exact"},
	{"interpreter has no prefix rule", execReq("python3 x.py a"), "exact kind", "exact"},
	{"chain", execReq("cd a && make test"), "exact kind", "exact"},
	{"hidden command", execReq("echo $(id)"), "", ""},
	{"writes a file", execReq("echo a > b"), "", ""},
	{"own file", Request{BotID: "B1", Kind: "edit", Title: "Edit", Preview: home + "/notes/a.md"}, "exact folder kind", "folder"},
	{"other file", Request{BotID: "B1", Kind: "edit", Title: "Edit", Preview: "/var/www/site/a.html"}, "exact folder kind", "exact"},
	{"system file", Request{BotID: "B1", Kind: "edit", Title: "Edit", Preview: "/etc/passwd"}, "exact kind", "exact"},
	{"path with ..", Request{BotID: "B1", Kind: "edit", Title: "Edit", Preview: home + "/a/../../x"}, "exact kind", "exact"},
	{"delete file", Request{BotID: "B1", Kind: "delete", Title: "Delete", Preview: home + "/notes/a.md"}, "exact folder", "folder"},
	{"web page", Request{BotID: "B1", Kind: "fetch", Title: "Fetch", Preview: "https://a.example/x?y=*"}, "exact site kind", "exact"},
	{"web page with a login", Request{BotID: "B1", Kind: "fetch", Title: "Fetch", Preview: "https://u:p@a.example/x"}, "exact kind", "exact"},
	{"connection tool", Request{BotID: "B1", Kind: "mcp", Server: "github", Tool: "create_issue", Title: "x"}, "tool", "tool"},
	{"computer shell", Request{BotID: "B1", Kind: "computer", Server: "acorn", Tool: "computer_shell", Title: "x", Preview: "brew install jq"}, "exact prefix kind", "exact"},
	{"apple script", Request{BotID: "B1", Kind: "computer", Server: "acorn", Tool: "computer_applescript", Title: "x", Preview: "tell app \"Mail\" to quit"}, "exact tool", "exact"},
	{"email", Request{BotID: "B1", Kind: "acorn", Server: "acorn", Tool: "email_send", Title: "x", Preview: "a@x.org, b@x.org"}, "exact", "exact"},
	{"secret", Request{BotID: "B1", Kind: KindSecret, Server: "acorn", Tool: "secret_run", Title: "x",
		Input: domain.MustJSON(map[string]any{"names": []string{"TOKEN"}, "command": "deploy *"})}, "exact", "exact"},
	{"question", Request{BotID: "B1", Kind: KindQuestion, Title: "Which?"}, "", ""},
	{"secret request", Request{BotID: "B1", Kind: KindSecretRequest, Title: "Give"}, "", ""},
}

// Every choice on a card must cover the request it is on (else "Always
// allow" is a lie), and a narrower choice must not cover more than a wider.
func TestRuleChoices(t *testing.T) {
	var probes []Request
	for _, c := range choiceCases {
		probes = append(probes, c.req)
	}
	probes = append(probes, execReq("cat a.tmp"), execReq("git push --force"), execReq("git push x; rm -rf /"), execReq("rm -rf buildx"),
		Request{BotID: "B1", Kind: "edit", Preview: home + "/notes/deep/b.md"}, Request{BotID: "B1", Kind: "edit", Preview: home + "/other.md"},
		Request{BotID: "B1", Kind: "fetch", Preview: "https://a.example/x?y=1"}, Request{BotID: "B1", Kind: "fetch", Preview: "https://a.example.evil.org/"})
	for _, c := range choiceCases {
		t.Run(c.name, func(t *testing.T) {
			got, why := allowChoices(stored(c.req), nil)
			if ids(got) != c.want {
				t.Fatalf("choices %q (%s), want %q", ids(got), why, c.want)
			}
			if c.want == "" && c.req.Kind == "execute" && why == "" {
				t.Fatal("no reason why there is no rule")
			}
			std := ""
			for i, x := range got {
				if x.standard {
					std += x.ID
				}
				rule := x.rule(domain.Ptr("B1"), domain.ActionAllow)
				if r := bestRule([]domain.ApprovalRule{rule}, c.req); r == nil {
					t.Errorf("%s does not cover its own request", x.ID)
				}
				if i == 0 {
					continue
				}
				narrow := got[i-1].rule(domain.Ptr("B1"), domain.ActionAllow)
				for _, p := range probes {
					if ruleMatches(narrow, p) && !ruleMatches(rule, p) {
						t.Errorf("%s covers %q, but the wider %s does not", got[i-1].ID, p.Preview, x.ID)
					}
				}
			}
			if std != c.std {
				t.Errorf("standard %q, want %q", std, c.std)
			}
		})
	}
}

// The exact choice covers its own text only: a wildcard in a command stays
// a letter of the command (it used to become a pattern).
func TestExactRuleIsLiteral(t *testing.T) {
	for _, c := range []struct{ made, other string }{
		{"cat *.tmp", "cat secret.tmp"}, {"ls a?c", "ls abc"}, {"git push origin main", "git push origin main2"}, {"ls", "LS"},
	} {
		cs, _ := allowChoices(stored(execReq(c.made)), nil)
		rule := cs[0].rule(domain.Ptr("B1"), domain.ActionAllow)
		if !ruleMatches(rule, execReq(c.made)) || ruleMatches(rule, execReq(c.other)) {
			t.Errorf("rule for %q: own %v, %q %v", c.made, ruleMatches(rule, execReq(c.made)), c.other, ruleMatches(rule, execReq(c.other)))
		}
	}
	// D19 holds for a literal rule too: one written by hand for a line with
	// hidden commands allows nothing, but can deny.
	r := domain.ApprovalRule{ID: "r", Match: domain.RuleMatch{Kind: "execute", Pattern: "echo $(id)", Exact: true}, Action: domain.ActionAllow}
	if ruleMatches(r, execReq("echo $(id)")) {
		t.Error("a literal allow rule covers a hidden command")
	}
	r.Action = domain.ActionDeny
	if !ruleMatches(r, execReq("echo $(id)")) {
		t.Error("a literal deny rule does not work")
	}
}

func TestFolderRuleDoesNotLeaveTheFolder(t *testing.T) {
	cs, _ := allowChoices(stored(Request{BotID: "B1", Kind: "edit", Title: "Edit", Preview: home + "/notes/a.md"}), nil)
	for _, c := range cs {
		if c.ID != ChoiceFolder {
			continue
		}
		rule := c.rule(domain.Ptr("B1"), domain.ActionAllow)
		for p, want := range map[string]bool{home + "/notes/b.md": true, home + "/notes/x/b.md": true, home + "/notes2/b.md": false,
			home + "/notes/../../../../../etc/passwd": false, home + "/notes/../b.md": false} {
			if got := ruleMatches(rule, Request{BotID: "B1", Kind: "edit", Preview: p}); got != want {
				t.Errorf("%s: %v, want %v", p, got, want)
			}
		}
	}
}

// A rule that says "ask" wins over a new allow rule: then nothing is
// offered, and the card says why.
func TestChoicesRespectOtherRules(t *testing.T) {
	ask := domain.ApprovalRule{ID: "ask", BotID: domain.Ptr("B1"), Match: domain.RuleMatch{Kind: "execute", Pattern: "git push origin main", Exact: true}, Action: domain.ActionAsk}
	cs, why := allowChoices(stored(execReq("git push origin main")), []domain.ApprovalRule{ask})
	if len(cs) != 0 || !strings.Contains(why, "One of your rules") {
		t.Fatalf("%q %q", ids(cs), why)
	}
	// A bot's own rule beats one for all bots, so only that is not offered.
	ask.Match = domain.RuleMatch{Kind: "execute"}
	cs, _ = allowChoices(stored(execReq("git push origin main")), []domain.ApprovalRule{ask})
	if len(cs) == 0 {
		t.Fatal("a narrow rule beats a wide one and must be offered")
	}
	for _, c := range cs {
		if c.AllBots {
			t.Errorf("%s offered for all bots although the bot's own rule wins", c.ID)
		}
	}
}

func pendingOne(t *testing.T, s *Service) domain.ApprovalRequest {
	t.Helper()
	var ps []domain.ApprovalRequest
	eventually(t, func() bool {
		ps, _ = s.store.ApprovalRequests(context.Background(), domain.ApprovalPending, 10)
		return len(ps) == 1
	})
	return ps[0]
}

func TestAlwaysWithScope(t *testing.T) {
	ctx := context.Background()
	s, st, b := newService(t)
	ask := func(cmd string) <-chan Decision {
		ch := make(chan Decision, 1)
		req := execReq(cmd)
		req.BotID = b.ID
		go func() { ch <- s.Ask(ctx, req) }()
		return ch
	}
	ch := ask("git push origin main")
	r := pendingOne(t, s)
	if len(r.RuleChoices) != 3 || r.RuleChoices[0].ID != ChoiceExact {
		t.Fatalf("choices on the card: %+v", r.RuleChoices)
	}
	for _, sc := range []domain.RuleScope{{Choice: "folder"}, {Choice: ""}, {Choice: "../x"}} {
		if _, err := s.DecideWith(ctx, r.ID, Answer{Decision: domain.DecisionAllowAlways, Scope: &sc}, "x"); !errors.Is(err, ErrBadScope) {
			t.Fatalf("scope %+v: %v", sc, err)
		}
	}
	if rs, _ := st.Rules(ctx); len(rs) != 0 {
		t.Fatalf("a refused scope left a rule: %+v", rs)
	}
	if _, err := s.DecideWith(ctx, r.ID, Answer{Decision: domain.DecisionAllowAlways, Scope: &domain.RuleScope{Choice: ChoicePrefix, AllBots: true}}, "x"); err != nil {
		t.Fatal(err)
	}
	if d := <-ch; !d.Allowed || d.RuleID == "" {
		t.Fatalf("%+v", d)
	}
	rs, _ := st.Rules(ctx)
	if len(rs) != 1 || rs[0].BotID != nil || rs[0].Match.Pattern != "git push *" {
		t.Fatalf("rules %+v", rs)
	}
	if err := st.DeleteRule(ctx, rs[0].ID); err != nil {
		t.Fatal(err)
	}
	// Nothing can cover this one: "always" then counts once, without a rule.
	ch = ask("echo $(id)")
	r = pendingOne(t, s)
	if len(r.RuleChoices) != 0 || r.NoRule == "" {
		t.Fatalf("card %+v", r.ApprovalDetails)
	}
	if _, err := s.Decide(ctx, r.ID, domain.DecisionAllowAlways, "", "x"); err != nil {
		t.Fatal(err)
	}
	if d := <-ch; !d.Allowed || d.RuleID != "" {
		t.Fatalf("%+v", d)
	}
	if rs, _ := st.Rules(ctx); len(rs) != 0 {
		t.Fatalf("rules %+v", rs)
	}
}

func TestAlwaysNeedsTheOption(t *testing.T) {
	ctx := context.Background()
	s, st, b := newService(t)
	go s.Ask(ctx, Request{BotID: b.ID, Kind: "execute", Server: "acorn", Tool: "routine_watch_command", Title: "x", Preview: "ls",
		Options: []domain.ApprovalOption{{ID: domain.DecisionAllowOnce, Kind: domain.DecisionAllowOnce}, {ID: domain.DecisionDeny, Kind: domain.DecisionDeny}}})
	r := pendingOne(t, s)
	for _, d := range []string{domain.DecisionAllowAlways, domain.DecisionDenyAlways} {
		if _, err := s.Decide(ctx, r.ID, d, "", "x"); !errors.Is(err, ErrBadDecision) {
			t.Fatalf("%s: %v", d, err)
		}
	}
	if rs, _ := st.Rules(ctx); len(rs) != 0 {
		t.Fatalf("rules %+v", rs)
	}
	_, _ = s.Decide(ctx, r.ID, domain.DecisionDeny, "", "x")
}

func TestEmailEdit(t *testing.T) {
	ctx := context.Background()
	s, st, b := newService(t)
	m := Email{From: "bot@x.org", To: []string{"a@x.org"}, Subject: "Hi", Text: "Hello"}
	ask := func() (<-chan Decision, domain.ApprovalRequest) {
		ch := make(chan Decision, 1)
		go func() {
			ch <- s.Check(ctx, Request{BotID: b.ID, Kind: "acorn", Server: "acorn", Tool: "email_send", Title: "mail",
				Preview: m.Recipients(), Input: domain.MustJSON(m), Editable: "email"})
		}()
		return ch, pendingOne(t, s)
	}
	ch, r := ask()
	edit := EmailEdit{To: []string{"B@x.org"}, Subject: "Hi\r\nBcc: evil@x.org", Text: "Hello there"}
	bad := []Answer{
		{Decision: domain.DecisionAllowAlways, Email: &edit}, // the rule would be about other people
		{Decision: domain.DecisionDeny, Email: &edit},
		{Decision: domain.DecisionAllowOnce, Email: &EmailEdit{Subject: "x", Text: "y"}},
		{Decision: domain.DecisionAllowOnce, Email: &EmailEdit{To: []string{"nobody"}, Subject: "x", Text: "y"}},
		{Decision: domain.DecisionAllowOnce, Email: &EmailEdit{To: []string{"a@x.org"}, Subject: " ", Text: "y"}},
	}
	for i, a := range bad {
		if _, err := s.DecideWith(ctx, r.ID, a, "x"); err == nil {
			t.Fatalf("bad edit %d accepted", i)
		}
	}
	if _, err := s.DecideWith(ctx, r.ID, Answer{Decision: domain.DecisionAllowOnce, Email: &edit}, "x"); err != nil {
		t.Fatal(err)
	}
	d := <-ch
	var out Email
	if err := json.Unmarshal(d.Input, &out); err != nil {
		t.Fatal(err)
	}
	if !d.Allowed || out.From != "bot@x.org" || out.Recipients() != "b@x.org" || strings.ContainsAny(out.Subject, "\r\n") || out.Text != "Hello there" || len(d.Edits) != 3 {
		t.Fatalf("%+v %+v", d, out)
	}
	if rs, _ := st.Rules(ctx); len(rs) != 0 {
		t.Fatalf("an edit made a rule: %+v", rs)
	}
	// The edit was for one mail: the same request asks again.
	ch, r = ask()
	if _, err := s.DecideWith(ctx, r.ID, Answer{Decision: domain.DecisionAllowOnce, Email: &EmailEdit{To: m.To, Subject: m.Subject, Text: m.Text}}, "x"); err != nil {
		t.Fatal(err)
	}
	if d := <-ch; !d.Allowed || d.Input != nil || d.Edits != nil {
		t.Fatalf("no change must be no edit: %+v", d)
	}
}
