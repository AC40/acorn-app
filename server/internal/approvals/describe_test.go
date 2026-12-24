package approvals

import (
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestWarnings(t *testing.T) {
	cmd := func(s string) Request { return Request{Kind: "execute", Preview: s} }
	tool := func(server, name, input string) Request {
		return Request{Server: server, Tool: name, Kind: "other", Input: json.RawMessage(input)}
	}
	secret, _ := json.Marshal(map[string]any{"names": []string{"T"}, "command": "sh -c rm -rf ./x && echo $T"})
	for name, c := range map[string]struct {
		req  Request
		want string // kinds, in order
	}{
		"plain command":      {cmd("ls -la"), ""},
		"rm":                 {cmd("cd x && rm -rf y"), domain.WarnIrreversible},
		"rm in sh -c":        {cmd(`bash -lc "cd x; rm -rf y"`), domain.WarnIrreversible},
		"sh in sh":           {cmd(`sh -c "sh -c 'git push --force'"`), domain.WarnIrreversible + " " + domain.WarnLeaves},
		"a script file":      {cmd("sh build.sh"), ""},
		"sudo":               {cmd("sudo rm x"), domain.WarnAdmin + " " + domain.WarnIrreversible},
		"curl":               {cmd("curl https://example.com"), domain.WarnLeaves},
		"secret in a script": {Request{Kind: KindSecret, Server: "acorn", Tool: "secret_run", Input: secret}, domain.WarnSecret + " " + domain.WarnIrreversible},
		"reads":              {tool("gmail", "list_messages", `{"to":"a@x.org"}`), ""},
		"sends":              {tool("gmail", "send_message", `{"to":["a@x.org","b@x.org","c@x.org"]}`), domain.WarnSends + " " + domain.WarnLeaves},
		"pays":               {tool("shop", "createPayment", `{}`), domain.WarnCosts + " " + domain.WarnLeaves},
		"question":           {Request{Kind: KindQuestion, Title: "rm?"}, ""},
	} {
		var kinds []string
		for _, w := range Warnings(c.req) {
			if w.Text == "" {
				t.Errorf("%s: no text", name)
			}
			kinds = append(kinds, w.Kind)
		}
		if got := strings.Join(kinds, " "); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if w := Warnings(tool("gmail", "send_message", `{"to":["a@x.org","b@x.org"],"cc":"c@x.org"}`)); !strings.Contains(w[0].Text, "3 people") {
		t.Errorf("sends to %q", w[0].Text)
	}
}
