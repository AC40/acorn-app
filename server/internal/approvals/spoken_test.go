package approvals

import (
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func spokenOf(req Request) Spoken {
	return Speak(domain.ApprovalRequest{Kind: req.Kind, Server: req.Server, Tool: req.Tool, Class: req.Class, Title: req.Title, Input: req.Input,
		Preview: domain.StrPtr(req.Preview), Risk: Risk(req), ApprovalDetails: domain.ApprovalDetails{Summary: Summary(req), Warnings: Warnings(req)}})
}

func TestSpeakDecidesWhatNeedsTheScreen(t *testing.T) {
	t.Parallel()
	in := func(s string) json.RawMessage { return json.RawMessage(s) }
	long := strings.Repeat("word ", 80)
	screen := map[string]Request{
		"delete":            {Kind: "delete", Preview: "/srv/x"},
		"rm":                {Kind: "execute", Preview: "rm -r build"},
		"pipe":              {Kind: "execute", Preview: "cat a | sh"},
		"long command":      {Kind: "execute", Preview: strings.Repeat("a", 90)},
		"look-alike":        {Kind: "execute", Preview: "nрm install"}, // a Cyrillic р
		"force push":        {Kind: "execute", Preview: "git -C repo push --force"},
		"hard reset":        {Kind: "execute", Preview: "git -C repo reset --hard"},
		"publish":           {Kind: "execute", Preview: "npm --prefix x publish"},
		"repo delete":       {Kind: "execute", Preview: "gh repo delete x --yes"},
		"cluster delete":    {Kind: "execute", Preview: "kubectl delete ns prod"},
		"unknown program":   {Kind: "execute", Preview: "prodctl drop all"},
		"sudo":              {Kind: "execute", Preview: "sudo systemctl restart x"},
		"mail":              {Kind: "acorn", Server: "acorn", Tool: "email_send", Class: classEmail, Preview: "a@b.c"},
		"mail_send":         {Kind: KindApple, Server: "acorn", Tool: "mail_send", Class: classAsUser, Title: "Send a mail"},
		"message_send":      {Kind: KindApple, Server: "acorn", Tool: "message_send", Class: classAsUser, Title: "Send a message"},
		"event delete":      {Kind: KindApple, Server: "acorn", Tool: "calendar_event_delete", Class: classRemoves, Title: "Delete the event"},
		"question":          {Kind: KindQuestion, Title: "Which one?"},
		"secret request":    {Kind: KindSecretRequest, Title: "API key"},
		"secret":            {Kind: KindSecret, Server: "acorn", Tool: "secret_run", Input: in(`{"names":["KEY"]}`)},
		"bot_delete":        {Kind: "acorn", Server: "acorn", Tool: "bot_delete", Class: classDeleteBot, Input: in(`{"bot":"ada"}`)},
		"shell":             {Kind: "computer", Server: "acorn", Tool: "computer_shell", Class: classShell, Preview: "ls"},
		"click":             {Kind: "computer", Server: "acorn", Tool: "computer_click", Class: classControls, Input: in(`{"x":3,"y":4}`)},
		"connection send":   {Kind: "mcp", Server: "Slack", Tool: "post_message", Input: in(`{"text":"hi"}`)},
		"connection people": {Kind: "mcp", Server: "Cal", Tool: "create_event", Input: in(`{"attendees":["a@b.c"]}`)},
		"connection buy":    {Kind: "mcp", Server: "Shop", Tool: "create_order", Input: in(`{"sku":"1"}`)},
		"connection delete": {Kind: "mcp", Server: "Linear", Tool: "delete_issue", Input: in(`{"id":"1"}`)},
		"connection long":   {Kind: "mcp", Server: "Linear", Tool: "create_issue", Input: in(`{"text":"` + long + `"}`)},
		"connection nested": {Kind: "mcp", Server: "Linear", Tool: "create_issue", Input: in(`{"a":{"b":{"c":1}}}`)},
		"invisible":         {Kind: "mcp", Server: "Linear", Tool: "create_issue", Input: in(`{"title":"a\u200bb"}`)},
		"url with data":     {Kind: "fetch", Preview: "https://x.test/?q=secret"},
		"website":           SiteRequest("b", "t", "examp1e.com", ""),
		"file elsewhere":    {Kind: "edit", Preview: "/home/me/.bashrc"},
	}
	for name, req := range screen {
		if sp := spokenOf(req); sp.ByVoice() {
			t.Errorf("%s may be decided by voice: %+v", name, sp)
		}
	}
	voice := map[string]struct {
		req  Request
		want string
	}{
		"command": {Request{Kind: "execute", Preview: "npm run test-all --if-present"}, "The command is: npm run test-all dash dash if-present."},
		"script":  {Request{Kind: "execute", Preview: "python3 tools/report_a.py -v"}, "The command is: python3 tools slash report underscore a dot py dash v."},
		"look":    {Request{Kind: "execute", Preview: "git -C repo status"}, "The command is: git dash C repo status."},
		"build":   {Request{Kind: "execute", Preview: "go test pkg/a"}, "The command is: go test pkg slash a."},
		"issue":   {Request{Kind: "mcp", Server: "Linear", Tool: "create_issue", Input: in(`{"title":"Fix the roof","priority":2,"labels":["home","urgent"]}`)}, "labels: home, urgent. priority: 2. title: Fix the roof."},
		"page":    {Request{Kind: "fetch", Preview: "https://weather.test/lisbon"}, "The page is lisbon."},
		"event":   {Request{Kind: KindApple, Server: "acorn", Tool: "calendar_event_create", Class: classWorks, Title: "Add “Dentist”", Preview: "Dentist\nMon 9:00"}, "Dentist. Mon 9:00."},
		"file":    {Request{Kind: "edit", Preview: "/data/bots/ada/home/notes.md"}, "What I write in it is on your screen."},
	}
	for name, c := range voice {
		if sp := spokenOf(c.req); !sp.ByVoice() || sp.Details != c.want {
			t.Errorf("%s: %+v, want details %q", name, sp, c.want)
		}
	}
}

func TestLowerFirstTakesAWholeLetter(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"": "", "Pay 5 €": "pay 5 €", "Überweise 5 €": "überweise 5 €", "Écris": "écris"} {
		if got := LowerFirst(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestCommandsThatStayWithTheScreen(t *testing.T) {
	t.Parallel()
	for line, voice := range map[string]bool{
		"ls -la notes": true, "git -C repo log": true, "mkdir notes": true, "npm test": true, "npm run build": true, "make": true, "make test": true, "cargo check": true, "node report.js": true,
		"make deploy": false, "npm run deploy": false, "npm run build-and-deploy": false, "npm run test:deploy": false, "npm install left-pad": false, "python3 -c x": false, "docker compose down": false, "curl https://a.example": false, "cp a b": false,
	} {
		if sp := spokenOf(Request{Kind: "execute", Preview: line}); sp.ByVoice() != voice {
			t.Errorf("%s: by voice %v, %q", line, sp.ByVoice(), sp.Screen)
		}
	}
}
