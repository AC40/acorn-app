package app

import (
	"slices"
	"strings"
	"testing"

	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/chief"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

type sessionTools struct {
	session domain.Session
	tools   []tools.Tool
}

func toolsOfEachSession(t *testing.T) (out []sessionTools) {
	t.Helper()
	ctx := t.Context()
	a, err := New(ctx, Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Full: true, RegistryURL: "-", AgentHome: t.TempDir(), SandboxMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "claude-acp"},
		Permissions: &domain.BotPermissions{ManageBots: true, MessageBots: true, UseComputer: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Apple.SetGrants(ctx, b.ID, []string{apple.Calendar, apple.Reminders, apple.Contacts, apple.Notes, apple.Mail, apple.Messages, apple.Location, apple.Health}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveMailAccount(ctx, domain.MailAccount{ID: "m", Address: "ann@home.test", BotIDs: []string{b.ID}}, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetSetting(ctx, "channel:e", `{"id":"e","kind":"email","botId":"`+b.ID+`","enabled":true,"email":{}}`); err != nil {
		t.Fatal(err)
	}
	if err := a.Channels.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Chief.Set(ctx, b.ID, chief.Patch{On: domain.Ptr(true)}); err != nil {
		t.Fatal(err)
	}
	calls := []tools.Call{{Session: domain.FrontSession(b.ID, 1)}}
	rs, err := a.Routines.List(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		calls = append(calls, tools.Call{Session: domain.RoutineSession(b.ID, r.ID)})
	}
	for _, c := range calls {
		ts, err := a.BotTools.ToolsFor(tools.WithCall(ctx, c), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, sessionTools{c.Session, ts})
	}
	return out
}

func everyTool(t *testing.T) map[string]tools.Tool {
	t.Helper()
	all := map[string]tools.Tool{}
	for _, s := range toolsOfEachSession(t) {
		for _, tool := range s.tools {
			all[tool.Name] = tool
		}
	}
	for _, name := range []string{"memory_save", "computer_shell", "mail_send", "mailbox_send", "email_send", "meeting_join", "work_add", "tell_user", "bot_delete"} {
		if _, ok := all[name]; !ok {
			t.Errorf("%s is missing: the bot does not have all there is", name)
		}
	}
	return all
}

func TestEachToolSaysWhatItIs(t *testing.T) {
	t.Parallel()
	acting := 0
	for name, tool := range everyTool(t) {
		if tool.Class.Effect == "" {
			t.Errorf("%s does not say what it can do (Class)", name)
		}
		if tool.Answer == "" {
			t.Errorf("%s does not say whose words it gives back (Answer)", name)
		}
		if tool.Class.Effect == domain.Reads {
			continue
		}
		acting++
		req := approvals.RequestFor(tools.Call{Tool: tool}, "")
		if s := approvals.Summary(req); approvals.Danger(req, nil) != "" && (s == "" || strings.HasPrefix(s, "use “")) {
			t.Errorf("%s: no sentence for its card (%q)", name, s)
		}
	}
	if acting < 60 {
		t.Errorf("only %d tools that act", acting)
	}
}

func TestASpokenYesIsEnoughOnlyForToolsWhoseCardSaysAll(t *testing.T) {
	t.Parallel()
	var enough []string
	for name, tool := range everyTool(t) {
		if tool.Class.SpokenYesIsEnough {
			enough = append(enough, name)
		}
	}
	if !slices.Equal(enough, []string{"computer_open"}) {
		t.Errorf("a spoken yes is enough for %v", enough)
	}
}

func TestToolsThatNeedTheUser(t *testing.T) {
	t.Parallel()
	all := everyTool(t)
	for name, asks := range map[string]domain.Asks{
		"mail_send": domain.Person, "message_send": domain.Person, "mailbox_send": domain.Person, "mailbox_reply": domain.Person,
		"calendar_event_delete": domain.Person, "reminder_delete": domain.Person,
		"email_send": domain.Always, "email_reply": domain.Always, "bot_delete": domain.Always,
	} {
		if got := all[name].Class.Asks; got != asks {
			t.Errorf("%s asks %q, want %q", name, got, asks)
		}
	}
	for _, name := range []string{"memory_save", "memory_update", "bot_create", "bot_update", "routine_create", "routine_update", "routine_delete",
		"computer_click", "computer_type", "computer_applescript", "computer_open", "mailbox_move", "meeting_join"} {
		if approvals.Danger(approvals.RequestFor(tools.Call{Tool: all[name]}, ""), nil) == "" {
			t.Errorf("%s passes without a check after text of others", name)
		}
	}
}

func TestRunsThatReadMailHaveNoToolThatActs(t *testing.T) {
	t.Parallel()
	runs, seen := 0, map[string]bool{}
	for _, s := range toolsOfEachSession(t) {
		if s.session.Kind != domain.SessionRoutine {
			continue
		}
		runs++
		for _, tool := range s.tools {
			seen[tool.Name] = true
			switch tool.Class.Effect {
			case domain.Reads, domain.Works, domain.Remembers:
			default:
				t.Errorf("%s: %s", tool.Name, tool.Class.Effect)
			}
		}
	}
	if runs == 0 || !seen["mailbox_read"] || !seen["tell_user"] {
		t.Errorf("%d runs with %v", runs, seen)
	}
}
