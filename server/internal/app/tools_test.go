package app

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

func appWithEverything(t *testing.T) (*App, domain.Bot) {
	t.Helper()
	ctx := t.Context()
	a, err := New(ctx, Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Full: true, RegistryURL: "-", AgentHome: t.TempDir(), SandboxMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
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
	return a, b
}

func everyTool(t *testing.T) map[string]tools.Tool {
	t.Helper()
	ctx := t.Context()
	a, b := appWithEverything(t)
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
		if tool.Answer == "" && tool.Forms() == nil {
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
	var enough, listed []string
	for name, tool := range everyTool(t) {
		if strings.HasPrefix(name, "computer_") && !tool.Unlisted {
			listed = append(listed, name)
		}
		if tool.Class.SpokenYesIsEnough {
			enough = append(enough, name)
		}
	}
	if !slices.Equal(enough, []string{"computer_open"}) {
		t.Errorf("a spoken yes is enough for %v", enough)
	}
	if slices.Sort(listed); !slices.Equal(listed, []string{"computer_act", "computer_apps", "computer_look", "computer_shell"}) {
		t.Errorf("listed for the computer: %v", listed)
	}
}

func TestOnlyGroupToolsAskUnlessAutonomous(t *testing.T) {
	t.Parallel()
	var asks []string
	for name, tool := range everyTool(t) {
		if tool.Class.AsksUnlessAutonomous {
			asks = append(asks, name)
		}
	}
	slices.Sort(asks)
	if !slices.Equal(asks, []string{"group_create", "group_update"}) {
		t.Errorf("these ask on Balanced too: %v", asks)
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
		"computer_act", "computer_click", "computer_type", "computer_applescript", "computer_open", "mailbox_move", "meeting_join"} {
		if approvals.Danger(approvals.RequestFor(tools.Call{Tool: all[name]}, ""), nil) == "" {
			t.Errorf("%s passes without a check after text of others", name)
		}
	}
}

func TestAMergedToolJoinsOnlyToolsOfTheSameRisk(t *testing.T) {
	t.Parallel()
	all := everyTool(t)
	word := regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)
	for name, tool := range all {
		if !tool.Unlisted {
			for _, w := range word.FindAllString(tool.Description+string(tool.InputSchema), -1) {
				if all[w].Unlisted {
					t.Errorf("%s sends the bot to %s, which it is not shown", name, w)
				}
			}
		}
		if old := tools.ListedName(name); old != name && (!tool.Unlisted || all[old].Unlisted || all[old].Name == "") {
			t.Errorf("%s should be an old name of %s", name, old)
		}
		forms := tool.Forms()
		for _, f := range forms {
			if old := all[f.Name]; old.Name == "" || tools.ListedName(f.Name) != name || f.Name != name && (f.Class != old.Class || f.Kind != old.Kind || f.Answer != old.Answer || f.Title != old.Title) {
				t.Errorf("%s: its form %s differs from the old tool", name, f.Name)
			}
			if f.Class != tool.Class || f.Kind != tool.Kind || f.Answer.Marked() != forms[0].Answer.Marked() {
				t.Errorf("%s joins %s, which has another risk", name, f.Name)
			}
		}
		if form := tools.FormOf(name, json.RawMessage(`{}`)); forms != nil && !slices.ContainsFunc(forms, func(f tools.Tool) bool { return f.Name == form }) {
			t.Errorf("%s runs %q, which it does not have", name, form)
		}
	}
}
