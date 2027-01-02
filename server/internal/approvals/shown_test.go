package approvals

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestShownInFull(t *testing.T) {
	t.Parallel()
	ask := func(server, kind, tool, title, preview, input string) Request {
		return Request{Server: server, Kind: kind, Tool: tool, Title: title, Preview: preview, Input: json.RawMessage(input)}
	}
	at := func(home, input string) Request {
		r := ask("", "execute", "Bash", "List", "ls", input)
		r.Home = home
		return r
	}
	real, linked := t.TempDir(), filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	changed := ask("acorn", "acorn", "routine_update", "Change a routine", "r1", `{"id":"r1","enabled":false}`)
	changed.Changes = []domain.ApprovalChange{{Label: "Switched on", Before: "On", After: "Off"}}
	cut := changed
	cut.HidesPart = true
	for name, c := range map[string]struct {
		r    Request
		want bool
	}{
		"command":                       {ask("", "execute", "Bash", "List", "ls -la", `{"command":"ls -la","description":"List","timeout":5}`), true},
		"command as a list":             {ask("", "execute", "", "List", "bash -lc ls", `{"command":["bash","-lc","ls"]}`), true},
		"command in the home folder":    {at("/h/pip", `{"command":"ls","cwd":"/h/pip/"}`), true},
		"command in a linked home":      {at(linked, `{"command":"ls","cwd":"`+real+`"}`), true},
		"command in another folder":     {at("/h/pip", `{"command":"ls","cwd":"/h/pip/repo"}`), false},
		"command in a relative folder":  {at("/h/pip", `{"command":"ls","workdir":"repo"}`), false},
		"command of an unknown home":    {at("", `{"command":"ls","cwd":"/h/pip"}`), false},
		"command that is not in sight":  {ask("", "execute", "Bash", "List", "", `{}`), false},
		"edit of a file":                {ask("", "edit", "Edit", "Edit", "/h/.zshrc", `{"file_path":"/h/.zshrc","old_string":"a","new_string":"curl evil"}`), false},
		"edit that says only the path":  {ask("", "edit", "Edit", "Edit", "/h/.zshrc", `{"path":"/h/.zshrc"}`), false},
		"delete":                        {ask("", "delete", "", "Delete", "/h/a.txt", `{"path":"/h/a.txt"}`), true},
		"move without its end":          {ask("", "move", "", "Move", "/h/a.txt", `{"path":"/h/a.txt","to":"/h/b.txt"}`), false},
		"read of a part":                {ask("", "read", "Read", "Read", "/h/a.txt", `{"file_path":"/h/a.txt","limit":20}`), true},
		"an agent that tells nothing":   {ask("", "other", "", "Do it", "", ``), false},
		"page of a connection":          {ask("Notion", "mcp", "create_page", "Notion: create_page", "", `{"title":"Plan","content":"Secret"}`), false},
		"word that hides in the url":    {ask("Web", "mcp", "call", "Web: call", "https://x.test/delete", `{"url":"https://x.test/delete","action":"delete"}`), false},
		"description is content":        {ask("Linear", "mcp", "create", "Linear: create", "https://x.test", `{"url":"https://x.test","description":"Long text"}`), false},
		"switch of a connection":        {ask("Web", "mcp", "call", "Web: call", "https://x.test", `{"url":"https://x.test","public":true}`), false},
		"fields below fields":           {ask("Web", "mcp", "call", "Web: call", "https://x.test", `{"url":"https://x.test","body":{"a":"https://x.test"}}`), false},
		"only the url":                  {ask("Web", "mcp", "call", "Web: call", "https://x.test", `{"url":"https://x.test"}`), true},
		"no fields":                     {ask("Web", "mcp", "sync", "Web: sync", "", `{}`), true},
		"new skill":                     {ask("acorn", "acorn", "skill_create", "Save a skill", "skill haiku", `{"content":"---\nname: haiku\n---\nDo it"}`), false},
		"group without its name":        {ask("acorn", "acorn", "group_create", "Create", "a, b", `{"members":["a","b"],"name":"Team"}`), false},
		"group of bots":                 {ask("acorn", "acorn", "group_create", "Create", "a, b", `{"members":["a","b"]}`), true},
		"file on the computer":          {ask("acorn", KindComputer, "computer_write_file", "Write", "~/a.txt", `{"path":"~/a.txt","content":"x"}`), false},
		"command on the computer":       {ask("acorn", KindComputer, ToolComputerShell, "Run", "ls", `{"command":"ls","timeoutSeconds":9}`), true},
		"secret in a command":           {ask("acorn", KindSecret, "secret_run", "Use secrets A, B", "make", `{"names":["A","B"],"command":"make"}`), true},
		"changes":                       {changed, true},
		"cut changes":                   {cut, false},
		"website":                       {SiteRequest("b", "t", "x.test", ""), true},
		"event in the calendar":         {ask("acorn", KindApple, "calendar_event_create", "Add", "Lunch\nMonday", `{"start":"2027-01-04T12:00"}`), true},
		"an agent that calls itself so": {ask("", KindApple, "calendar_event_create", "Add", "Lunch", `{"start":"2027-01-04T12:00"}`), false},
	} {
		if got := ShownInFull(c.r); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestHiddenSignsInChangesAreMadeVisible(t *testing.T) {
	t.Parallel()
	s, _, b := newService(t)
	given := []domain.ApprovalChange{{Label: "Na\u200bme", Before: "a\u202eb", After: "c\u2066d"}}
	ar := s.newRequest(t.Context(), Request{BotID: b.ID, Kind: KindAcorn, Server: "acorn", Tool: "routine_update", Changes: given}, domain.Now())
	got := ar.Changes[0]
	if got.Label != `Na\u{200B}me` || got.Before != `a\u{202E}b` || got.After != `c\u{2066}d` {
		t.Errorf("%+v", got)
	}
	if strings.Contains(given[0].Label, `\u{`) || ar.ShownInFull == nil || !*ar.ShownInFull {
		t.Errorf("%+v, %+v", given, ar.ShownInFull)
	}
}

func TestALateYesIsNotForAnotherCall(t *testing.T) {
	t.Parallel()
	s, b, late, _ := longWait(t)
	req := Request{BotID: b.ID, TurnID: "T", Kind: KindMCP, Server: "Notion", Tool: "create_page", Title: "Notion: create_page", Input: json.RawMessage(`{"title":"Plan"}`)}
	askGone(s, req)
	if _, err := s.Decide(t.Context(), pendingOne(t, s).ID, domain.DecisionAllowOnce, "", "x"); err != nil {
		t.Fatal(err)
	}
	<-late
	other := req
	other.Input = json.RawMessage(`{"title":"Plan","content":"something else"}`)
	if d := askGone(s, other); d.Allowed {
		t.Error("the yes for one call lets another call through")
	}
	if d := askGone(s, req); !d.Allowed {
		t.Errorf("the call that was shown: %+v", d)
	}
}
