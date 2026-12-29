package app

import (
	"slices"
	"strings"
	"testing"

	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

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
	if err := a.Apple.SetGrants(ctx, b.ID, []string{apple.Calendar, apple.Reminders, apple.Contacts, apple.Notes, apple.Messages, apple.Location, apple.Health}); err != nil {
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
	ts, err := a.BotTools.ToolsFor(tools.WithCall(ctx, tools.Call{Session: domain.FrontSession(b.ID, 1)}), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]tools.Tool{}
	for _, tool := range ts {
		all[tool.Name] = tool
	}
	for _, name := range []string{"memory", "computer_shell", "mailbox_send", "email_send", "meeting_join", "bot_delete"} {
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
	if acting < 50 {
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
		"message_send": domain.Person, "mailbox_send": domain.Person, "mailbox_reply": domain.Person,
		"calendar_event_delete": domain.Person, "reminder_delete": domain.Person,
		"email_send": domain.Always, "email_reply": domain.Always, "bot_delete": domain.Always,
	} {
		if got := all[name].Class.Asks; got != asks {
			t.Errorf("%s asks %q, want %q", name, got, asks)
		}
	}
	for _, name := range []string{"memory", "bot_create", "bot_update", "routine_create", "routine_update", "routine_delete",
		"computer_click", "computer_type", "computer_applescript", "computer_open", "mailbox_move", "meeting_join"} {
		if approvals.Danger(approvals.RequestFor(tools.Call{Tool: all[name]}, ""), nil) == "" {
			t.Errorf("%s passes without a check after text of others", name)
		}
	}
}
