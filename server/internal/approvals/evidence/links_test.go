package evidence

import (
	"context"
	"testing"
	"time"

	"acorn/internal/apple"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/mailaccounts"
	"acorn/internal/notify"
	"acorn/internal/tools"
)

// A link that came in a message is one the bot was given.
func TestLinkFromMessagesIsGiven(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"message_read", "message_search"} {
		e := newEnv(t)
		const link = "https://friend.example/party/4711"
		e.Item("acorn", tool, "acorn", "Come to "+link, map[string]string{"chat": "c1"})
		if !e.seenLink(t.Context(), e.Bot.ThreadID)(link) {
			t.Errorf("%s: the bot needs an approval to open a link it was given", tool)
		}
	}
}

// noCalendars: the user has no calendar account.
type noCalendars struct{ apple.Accounts }

func (noCalendars) ForBot(context.Context, string) ([]apple.Account, error) { return nil, nil }

// The table goes by the names of the tools: a tool with a new name must not
// drop out of it.
func TestToolsThatGiveTextOfOthersExist(t *testing.T) {
	t.Parallel()
	e, ctx := newEnv(t), t.Context()
	phone := apple.New(apple.Deps{Store: e.Store, Bus: events.NewBus(1), Approvals: e.Approvals, Engine: struct{ apple.Engine }{},
		Sender: struct{ apple.Sender }{}, Presence: struct{ apple.Presence }{}, Accounts: noCalendars{}}) // no device is asked
	if err := phone.SetGrants(ctx, e.Bot.ID, []string{apple.Mail, apple.Messages}); err != nil {
		t.Fatal(err)
	}
	mail, err := mailaccounts.New(ctx, mailaccounts.Deps{Store: e.Store, Bus: events.NewBus(1), Approvals: e.Approvals, Engine: struct{ mailaccounts.Engine }{}, Files: e.Files,
		Notify: notify.New(e.Store, e.Bus), DataDir: t.TempDir(), Arrived: func(string) {},
		Hidden: func(context.Context, string) (func(time.Time, string) string, error) { panic("no mail is read") }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mail.Close)
	now := domain.Now()
	if err := e.Store.SaveMailAccount(ctx, domain.MailAccount{ID: "m", Address: "me@home.test", BotIDs: []string{e.Bot.ID}, CreatedAt: now, UpdatedAt: now}, nil); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, p := range []tools.Provider{phone, mail} {
		l, err := p.ToolsFor(ctx, e.Bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range l {
			names[tool.Name] = true
		}
	}
	for name := range gives {
		if !names[name] {
			t.Errorf("no tool is called %q", name)
		}
	}
}
