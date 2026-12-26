package approvals

import (
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestWarnings(t *testing.T) {
	t.Parallel()
	cmd := func(s string) Request { return Request{Kind: "execute", Preview: s} }
	tool := func(server, name, input string) Request {
		return Request{Server: server, Tool: name, Kind: "other", Input: json.RawMessage(input)}
	}
	secret, _ := json.Marshal(map[string]any{"names": []string{"T"}, "command": "sh -c rm -rf ./x && echo $T"})
	for name, c := range map[string]struct {
		req  Request
		want string // kinds, in order
	}{
		"plain command":        {cmd("ls -la"), ""},
		"rm":                   {cmd("cd x && rm -rf y"), domain.WarnIrreversible},
		"rm in sh -c":          {cmd(`bash -lc "cd x; rm -rf y"`), domain.WarnIrreversible},
		"sh in sh":             {cmd(`sh -c "sh -c 'git push --force'"`), domain.WarnIrreversible + " " + domain.WarnLeaves},
		"a script file":        {cmd("sh build.sh"), ""},
		"sudo":                 {cmd("sudo rm x"), domain.WarnAdmin + " " + domain.WarnIrreversible},
		"force push elsewhere": {cmd("git -C repo push --force"), domain.WarnIrreversible + " " + domain.WarnLeaves},
		"reset elsewhere":      {cmd("git -C repo reset --hard"), domain.WarnIrreversible},
		"quoted program":       {cmd(`"rm" -rf x`), domain.WarnIrreversible},
		"publish elsewhere":    {cmd("npm --prefix x publish"), domain.WarnIrreversible + " " + domain.WarnLeaves},
		"repo delete":          {cmd("gh repo delete x --yes"), domain.WarnIrreversible + " " + domain.WarnLeaves},
		"script with -c":       {cmd("bash x.sh -c 'rm x'"), ""},
		"in a condition":       {cmd("if make; then git push; fi"), domain.WarnLeaves},
		"curl":                 {cmd("curl https://example.com"), domain.WarnLeaves},
		"secret in a script":   {Request{Kind: KindSecret, Server: "acorn", Tool: "secret_run", Input: secret}, domain.WarnSecret + " " + domain.WarnIrreversible},
		"reads":                {tool("gmail", "list_messages", `{"to":"a@x.org"}`), ""},
		"sends":                {tool("gmail", "send_message", `{"to":["a@x.org","b@x.org","c@x.org"]}`), domain.WarnSends + " " + domain.WarnLeaves},
		"pays":                 {tool("shop", "createPayment", `{}`), domain.WarnCosts + " " + domain.WarnLeaves},
		"question":             {Request{Kind: KindQuestion, Title: "rm?"}, ""},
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

// A card says what the bot wants to do, also for a tool whose kind would give
// another sentence.
func TestSummaryOfAcornTools(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ kind, tool, input, want string }{
		{KindFetch, "routine_event", `{"routine":"Mail","account":"ann@x.example"}`, "start the routine “Mail” for events of ann@x.example"},
		{"acorn", "meeting_join", `{"url":"https://meet.example/a"}`, "send a notetaker into a call"},
		{"acorn", "secret_keep", `{}`, "keep a value of yours in the vault"},
	} {
		if got := Summary(Request{Kind: c.kind, Server: "acorn", Tool: c.tool, Preview: "x", Input: []byte(c.input)}); got != c.want {
			t.Errorf("%s: %q", c.tool, got)
		}
	}
}

func TestWebSearchSaysWhatItSearches(t *testing.T) {
	req := Request{Kind: "fetch", Tool: "web_search", Title: "Search the web: tide tables", Input: json.RawMessage(`{"query":"tide tables"}`)}
	what := Summary(req)
	if what != "search the web for “tide tables”" {
		t.Errorf("summary %q", what)
	}
	if details, screen := spokenDetails(req, what); details != "" || screen != "" {
		t.Errorf("read out %q %q", details, screen)
	}
	req.Input = json.RawMessage(`{"query":"` + strings.Repeat("tide ", 100) + `"}`)
	if _, screen := spokenDetails(req, Summary(req)); screen == "" {
		t.Error("a long query is not for the ear")
	}
}
