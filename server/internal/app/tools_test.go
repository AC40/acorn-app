package app

import (
	"strings"
	"testing"

	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/chief"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// everyTool are the tools of a bot that may do all and has all there is.
func everyTool(t *testing.T) map[string]tools.Tool {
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
	all := map[string]tools.Tool{}
	for _, c := range calls {
		ts, err := a.BotTools.ToolsFor(tools.WithCall(ctx, c), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range ts {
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

// Each tool says where it is defined what it can do, and whose words it gives
// back. One that says nothing is safe, but it asks each time and is fenced, so
// that nobody wants to use it.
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

// What goes out in the name of the user, or is gone for good, is never decided
// without a person. What can do harm behind the back of the user is checked.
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
