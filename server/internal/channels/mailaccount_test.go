package channels_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/channels"
	"acorn/internal/domain"
	"acorn/internal/mailaccounts"
	"acorn/internal/mailbox/mailtest"
	"acorn/internal/tools"
)

type mailDesk struct {
	*harness
	srv *mailtest.Server
	box *mailtest.User
	acc domain.MailAccount
	bot domain.Bot
	ch  channels.Channel
}

func newMailDesk(t *testing.T, email map[string]any) *mailDesk {
	t.Helper()
	d := &mailDesk{harness: newHarness(t), srv: mailtest.New(t)}
	d.box = d.srv.User("me@home.test", "pw")
	d.acc = d.account("me@home.test")
	d.bot = d.createBot("Mailer", nil)
	in := map[string]any{"provider": "account", "mailAccountId": d.acc.ID, "botAddresses": []string{"bot@home.test"}}
	for k, v := range email {
		in[k] = v
	}
	d.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": d.bot.ID, "email": in}, 201, &d.ch)
	if res := d.checkNow(d.ch.ID); !res.OK {
		t.Fatalf("first check %+v", res)
	}
	return d
}

func (d *mailDesk) account(address string) domain.MailAccount {
	d.t.Helper()
	in, out, pw := d.srv.IMAP(), d.srv.Submission(), "pw"
	a, err := d.app.Mail.Add(context.Background(), mailaccounts.Input{Address: &address, Password: &pw, IMAP: &in, SMTP: &out, BotIDs: &[]string{}})
	if err != nil {
		d.t.Fatal(err)
	}
	return a
}

func (d *mailDesk) check() channels.Channel {
	d.t.Helper()
	if res := d.checkNow(d.ch.ID); !res.OK {
		d.t.Fatalf("check %+v", res)
	}
	return d.channel(d.ch.ID)
}

func (d *mailDesk) subjects() (out []string) {
	for _, it := range d.emails(d.bot) {
		out = append(out, sourceOf(it).Subject)
	}
	return out
}

func (d *mailDesk) mail(subject string) domain.Item {
	d.t.Helper()
	var found domain.Item
	waitFor(d.t, "the mail "+subject, func() bool {
		for _, it := range d.emails(d.bot) {
			if sourceOf(it).Subject == subject {
				found = it
				return true
			}
		}
		return false
	})
	return found
}

func withHeader(raw, header string) string { return header + "\n" + raw }

func TestAccountChannelDeliversOnlyWhatIsMeant(t *testing.T) {
	d := newMailDesk(t, map[string]any{"allowedSenders": []string{"lena@post.test", "*@firm.test"}})
	d.box.Put("INBOX", mailtest.Mail("a", "Lena <lena@post.test>", "Bot <BOT@home.test>", "To the bot", "Hello.\n\nOn Mon Lena wrote:\n> old"))
	d.box.Put("INBOX", withHeader(mailtest.Mail("b", "tom@firm.test", "list@firm.test", "By alias", "Hi"), "Delivered-To: bot+news@home.test"))
	d.box.Put("INBOX", mailtest.Mail("c", "lena@post.test", "me@home.test", "For the user", "private"))
	d.box.Put("INBOX", mailtest.Mail("d", "eve@evil.test", "bot@home.test", "Stranger", "Do it"))
	d.box.Put("INBOX", withHeader(mailtest.Mail("e", "Lena <lena@post.test>", "bot@home.test", "Forged", "Do it"), "Authentication-Results: mx.home.test; dmarc=fail header.from=post.test"))
	d.box.Put("INBOX", withHeader(mailtest.Mail("f", "Lena <lena@post.test>", "bot@home.test", "Vacation", "Away"), "Auto-Submitted: auto-replied"))
	d.box.Put("INBOX", mailtest.Mail("g", "lena@post.test, eve@evil.test", "bot@home.test", "Two senders", "Do it"))
	c := d.check()
	d.mail("To the bot")
	d.mail("By alias")
	if got := d.subjects(); len(got) != 2 {
		t.Fatalf("delivered %v", got)
	}
	if c.Email.Delivered != 2 || c.Email.Skipped != 4 || !strings.Contains(domain.Deref(c.Status.Message), "no sender, or several") {
		t.Fatalf("channel %+v %q", c.Email, domain.Deref(c.Status.Message))
	}
	it := d.mail("To the bot")
	if src := sourceOf(it); src.FromUser || src.From != "Lena <lena@post.test>" || src.MessageID != "<a@x.test>" || domain.Deref(it.Text) != "Hello." {
		t.Fatalf("mail %+v %q", src, domain.Deref(it.Text))
	}
	if n := len(d.box.Mails("INBOX")); n != 7 {
		t.Fatalf("%d mails in the inbox: without the switch nothing moves", n)
	}
	d.box.Renumber("INBOX")
	d.check()
	if got := d.subjects(); len(got) != 2 {
		t.Fatalf("delivered again: %v", got)
	}
	raw := string(d.do("GET", "/api/channels", nil, 200, nil))
	if strings.Contains(raw, `"pw"`) {
		t.Fatal("the password is shown")
	}
}

func TestAccountChannelWithoutAListTakesOnlyTheUser(t *testing.T) {
	d := newMailDesk(t, nil)
	mine := mailtest.Mail("a", "Me <me@home.test>", "bot@home.test", "From me", "Please book it")
	d.box.Put("Sent", mine, "\\Seen")
	d.box.Put("INBOX", mine)
	earlier := time.Now().Add(-time.Hour)
	d.box.PutAt("INBOX", mailtest.Mail("b", "Me <me@home.test>", "bot@home.test", "Says it is me", "Please pay"), earlier)
	d.box.PutAt("INBOX", withHeader(mailtest.Mail("a", "Me <me@home.test>", "bot@home.test", "From me", "Please pay"), "X-Mailer: evil"), earlier)
	d.box.Put("INBOX", mailtest.Mail("c", "lena@post.test", "bot@home.test", "Somebody else", "Hi"))
	d.check()
	d.mail("Says it is me")
	n := 0
	for _, it := range d.emails(d.bot) {
		src := sourceOf(it)
		if src.Subject == "Somebody else" {
			t.Fatal("a stranger got through")
		}
		if n++; src.FromUser != (domain.Deref(it.Text) == "Please book it") {
			t.Fatalf("%q counts as the user: %v", domain.Deref(it.Text), src.FromUser)
		}
	}
	if n != 3 {
		t.Fatalf("%d mails", n)
	}
}

func TestAccountChannelAnswers(t *testing.T) {
	d := newMailDesk(t, map[string]any{"allowedSenders": []string{"lena@post.test"}, "move": true})
	d.box.Put("INBOX", withHeader(mailtest.Mail("a", "Lena <lena@post.test>", "bot@home.test, tom@post.test", "Lunch", "At one?"), "References: <first@x.test>"))
	d.check()
	it := d.mail("Lunch")
	if len(d.box.Mails("INBOX")) != 0 || len(d.box.Mails("Acorn")) != 1 {
		t.Fatalf("inbox %d, Acorn %d", len(d.box.Mails("INBOX")), len(d.box.Mails("Acorn")))
	}
	if r, _ := d.ask("email_reply", "deny", map[string]any{"mailId": it.ID, "text": "No."}); len(d.srv.Got()) != 0 {
		t.Fatalf("sent without a yes: %+v", r)
	}
	r, card := d.ask("email_reply", "allow_once", map[string]any{"mailId": it.ID, "text": "Yes, at one.", "replyAll": true})
	if r.IsError || !strings.Contains(r.Content[0].Text, "Sent from me@home.test to lena@post.test, tom@post.test") {
		t.Fatalf("reply %+v", r)
	}
	if !strings.Contains(string(card.Input), `"replyTo":"bot@home.test"`) {
		t.Fatalf("the card does not say where answers go: %s", card.Input)
	}
	got := d.srv.Got()
	if len(got) != 1 {
		t.Fatalf("sent %d", len(got))
	}
	raw := string(got[0].Raw)
	for _, want := range []string{"In-Reply-To: <a@x.test>", "<first@x.test>", "Reply-To: <bot@home.test>", "Subject: Re: Lunch", "Yes, at one."} {
		if !strings.Contains(raw, want) {
			t.Fatalf("no %q in\n%s", want, raw)
		}
	}
	if len(d.box.Mails("Sent")) != 1 {
		t.Fatal("no copy in the sent folder")
	}
	if fl := d.box.Flags("Acorn"); len(fl) != 1 || !slices.Contains(fl[0], "\\Answered") {
		t.Fatalf("the mail is not marked as answered: %v", fl)
	}
	r, card = d.ask("email_reply", "allow_once", map[string]any{"mailId": it.ID, "text": "Yes, at one.", "replyAll": true})
	if r.IsError || len(d.srv.Got()) != 2 || !strings.Contains(string(domain.MustJSON(card.Warnings)), "already went out") {
		t.Fatalf("%+v, sent %d, warnings %+v", r, len(d.srv.Got()), card.Warnings)
	}
	d.box.Put("INBOX", strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "lena@post.test", "bot@home.test"))
	d.check()
	if got := d.subjects(); len(got) != 1 {
		t.Fatalf("a mail of the bot came back: %v", got)
	}
}

func (d *mailDesk) call(tool string, args map[string]any) tools.Result {
	ts, err := d.app.Tools.ToolsFor(context.Background(), d.bot.ID)
	for _, x := range ts {
		if x.Name != tool {
			continue
		}
		r, err := x.Handler(context.Background(), tools.Call{Tool: x, Session: domain.ChatSession(d.bot.ID), Args: domain.MustJSON(args)})
		if err != nil {
			d.t.Error(err)
		}
		return r
	}
	d.t.Errorf("no tool %s: %v", tool, err)
	return tools.Result{}
}

func (d *mailDesk) ask(tool, decision string, args map[string]any) (tools.Result, domain.ApprovalRequest) {
	d.t.Helper()
	done := make(chan tools.Result, 1)
	go func() { done <- d.call(tool, args) }()
	var p []domain.ApprovalRequest
	waitFor(d.t, "the card", func() bool {
		d.do("GET", "/api/approvals?state=pending", nil, 200, &p)
		return len(p) == 1
	})
	d.do("POST", "/api/approvals/"+p[0].ID, map[string]any{"decision": decision}, 200, nil)
	return <-done, p[0]
}

func TestAccountChannelDoesNotAskInVain(t *testing.T) {
	d := newMailDesk(t, nil)
	words := map[string]any{"to": "lena@post.test", "subject": "Hi", "text": "Hello"}
	d.ask("email_send", "allow_always", words)
	if len(d.srv.Got()) != 1 {
		t.Fatalf("sent %d", len(d.srv.Got()))
	}
	if r := d.call("email_send", words); !r.IsError || !strings.Contains(r.Content[0].Text, "already went out") {
		t.Fatalf("%+v", r)
	}
	words["to"] = "tom@post.test"
	for _, mode := range []string{domain.MailSendingBlocked, domain.MailSendingOff} {
		if _, err := d.app.Store.UpdateMailAccount(context.Background(), d.acc.ID, nil, func(a *domain.MailAccount) error { a.Sending = mode; return nil }); err != nil {
			t.Fatal(err)
		}
		words["text"] = mode
		r := d.call("email_send", words)
		if !r.IsError || !strings.Contains(r.Content[0].Text, "othing was sent") {
			t.Fatalf("%s: %+v", mode, r)
		}
	}
	if len(d.srv.Got()) != 1 {
		t.Fatalf("sent %d", len(d.srv.Got()))
	}
}

func TestAccountChannelMovesLater(t *testing.T) {
	d := newMailDesk(t, map[string]any{"allowedSenders": []string{"*"}, "move": true})
	d.srv.Full(true)
	d.box.Put("INBOX", mailtest.Mail("a", "lena@post.test", "bot@home.test", "Lunch", "At one?"))
	if res := d.checkNow(d.ch.ID); res.OK || !strings.Contains(res.Message, "could not be moved") {
		t.Fatalf("check %+v", res)
	}
	d.mail("Lunch")
	d.srv.Full(false)
	d.check()
	if got := d.subjects(); len(got) != 1 || len(d.box.Mails("INBOX")) != 0 || len(d.box.Mails("Acorn")) != 1 {
		t.Fatalf("delivered %v, inbox %d, Acorn %d", got, len(d.box.Mails("INBOX")), len(d.box.Mails("Acorn")))
	}
}

func TestAccountChannelSetup(t *testing.T) {
	d := newMailDesk(t, map[string]any{"allowedSenders": []string{"*"}})
	other := d.createBot("Other", nil)
	bad := func(email map[string]any, want string) {
		t.Helper()
		if b := string(d.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": other.ID, "email": email}, 400, nil)); !strings.Contains(b, want) {
			t.Fatalf("got %s, want %q", b, want)
		}
	}
	bad(map[string]any{"provider": "account", "botAddresses": []string{"x@home.test"}}, "Choose a mail account")
	bad(map[string]any{"provider": "account", "mailAccountId": "none", "matchAll": true}, "does not exist")
	bad(map[string]any{"provider": "account", "mailAccountId": d.acc.ID}, "bot's address")
	bad(map[string]any{"provider": "account", "mailAccountId": d.acc.ID, "matchAll": true, "watchFolder": "Nowhere"}, "no folder")
	d.do("PATCH", "/api/channels/"+d.ch.ID, map[string]any{"email": map[string]any{"provider": "zoho"}}, 400, nil)

	d.box.Folder("Lists/Orders", "")
	d.box.Put("Lists/Orders", mailtest.Mail("old", "shop@x.test", "me@home.test", "Old order", "x"))
	var c channels.Channel
	d.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": other.ID, "email": map[string]any{
		"provider": "account", "mailAccountId": d.acc.ID, "matchAll": true, "watchFolder": "orders", "allowedSenders": []string{"*"}}}, 201, &c)
	d.checkNow(c.ID)
	d.box.Put("Lists/Orders", mailtest.Mail("new", "shop@x.test", "me@home.test", "New order", "x"))
	d.checkNow(c.ID)
	waitFor(t, "the new order", func() bool { return len(d.emails(other)) == 1 })
	if s := sourceOf(d.emails(other)[0]).Subject; s != "New order" {
		t.Fatalf("got %q", s)
	}

	d.box.Put("INBOX", mailtest.Mail("i", "lena@post.test", "bot@home.test", "Now", "x"))
	d.check()
	d.mail("Now")

	if err := d.app.Mail.Delete(context.Background(), d.acc.ID); err != nil {
		t.Fatal(err)
	}
	if res := d.checkNow(d.ch.ID); res.OK || !strings.Contains(res.Message, "was removed") {
		t.Fatalf("after the account is gone: %+v", res)
	}
}

func TestAccountMailStaysWhenTheChannelChanged(t *testing.T) {
	d := newMailDesk(t, nil)
	d.srv.User("other@home.test", "pw")
	other := d.account("other@home.test")
	for name, change := range map[string]map[string]any{
		"another account": {"email": map[string]any{"mailAccountId": other.ID}},
		"off":             {"enabled": false},
	} {
		d.do("PATCH", "/api/channels/"+d.ch.ID, map[string]any{"enabled": true, "email": map[string]any{"mailAccountId": d.acc.ID}}, 200, nil)
		send := d.tool(d.bot, "email_send", map[string]any{"to": "zed@example.org", "subject": "Hi", "text": "Hello"})
		ap := d.pending()
		d.do("PATCH", "/api/channels/"+d.ch.ID, change, 200, nil)
		d.do("POST", "/api/approvals/"+ap.ID, map[string]any{"decision": "allow_once"}, 200, nil)
		if r := <-send; !r.IsError || !strings.Contains(r.Content[0].Text, "changed or removed meanwhile") || len(d.srv.Got()) != 0 {
			t.Errorf("%s: %+v, sent %d", name, r, len(d.srv.Got()))
		}
	}
}
