package channels_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"acorn/internal/channels"
	"acorn/internal/domain"
	"acorn/internal/mailbox/mailtest"
	"acorn/internal/tools"
)

func (h *harness) checkNow(id string) channels.TestResult {
	h.t.Helper()
	var res channels.TestResult
	h.do("POST", "/api/channels/"+id+"/test", nil, 200, &res)
	return res
}

func (h *harness) emails(bot domain.Bot) []domain.Item {
	h.t.Helper()
	var out []domain.Item
	for _, it := range userMessages(h.items(bot.ThreadID)) {
		if s := sourceOf(it); s != nil && s.Kind == domain.SourceEmail {
			out = append(out, it)
		}
	}
	return out
}

func (h *harness) tool(bot domain.Bot, name string, args map[string]any) <-chan tools.Result {
	h.t.Helper()
	ctx := context.Background()
	ts, err := h.app.Tools.ToolsFor(ctx, bot.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, tl := range ts {
		if tl.Name != name {
			continue
		}
		out := make(chan tools.Result, 1)
		go func() {
			r, err := tl.Handler(ctx, tools.Call{Session: domain.ChatSession(bot.ID), Args: domain.MustJSON(args)})
			if err != nil {
				h.t.Error(err)
			}
			out <- r
		}()
		return out
	}
	h.t.Fatalf("no tool %s", name)
	return nil
}

func (h *harness) pending() domain.ApprovalRequest {
	h.t.Helper()
	var ps []domain.ApprovalRequest
	waitFor(h.t, "approval", func() bool {
		h.do("GET", "/api/approvals?state=pending", nil, 200, &ps)
		return len(ps) == 1
	})
	return ps[0]
}

func TestChannelOfADeletedBotRests(t *testing.T) {
	d := newMailDesk(t, map[string]any{"allowedSenders": []string{"*"}, "move": true})
	d.do("DELETE", "/api/bots/"+d.bot.ID, nil, 204, nil)
	gone := func() bool {
		s := d.channel(d.ch.ID).Status
		return s.State == channels.StateError && strings.Contains(domain.Deref(s.Message), "was deleted")
	}
	waitFor(t, "the channel says that the bot is gone", gone)
	if res := d.checkNow(d.ch.ID); res.OK || !strings.Contains(res.Message, "was deleted") || !gone() {
		t.Fatalf("check: %+v", res)
	}
	d.box.Put("INBOX", mailtest.Mail("a", "kim@post.test", "bot@home.test", "Are you there?", "x"))
	d.checkNow(d.ch.ID)
	if len(d.box.Mails("INBOX")) != 1 || !gone() {
		t.Fatalf("inbox %d, status %+v", len(d.box.Mails("INBOX")), d.channel(d.ch.ID).Status)
	}
	d.do("POST", "/api/deleted/bot/"+d.bot.ID+"/restore", nil, 200, nil)
	d.mail("Are you there?")
	if s := d.channel(d.ch.ID).Status; s.State == channels.StateError {
		t.Fatalf("status %+v", s)
	}
}

func TestAChannelOfAnOlderVersionTakesAMailAccount(t *testing.T) {
	d := newMailDesk(t, nil)
	ctx := context.Background()
	d.app.Channels.Close()
	if err := d.app.Store.SetSetting(ctx, "channel:"+d.ch.ID, `{"id":"`+d.ch.ID+`","kind":"email","name":"Mail","botId":"`+d.bot.ID+`","enabled":true,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z",`+
		`"email":{"provider":"zoho","accountAddress":"me@x.test","botAddresses":["bot@home.test"],"watchFolder":"Inbox","folder":"Acorn","pollSeconds":60,"dataCenter":"eu","clientId":"c","refreshTokenSecret":"R","primed":true}}`); err != nil {
		t.Fatal(err)
	}
	s := restarted(t, d.harness)
	if res, err := s.Test(ctx, d.ch.ID); err != nil || res.OK || !strings.Contains(res.Message, "mail account") {
		t.Fatalf("%+v %v", res, err)
	}
	provider := channels.ProviderAccount
	if _, err := s.Patch(ctx, d.ch.ID, channels.Input{Email: &channels.EmailInput{Provider: &provider, MailAccountID: &d.acc.ID}}); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Test(ctx, d.ch.ID); err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestEmailReplyAsksUntilThereIsARule(t *testing.T) {
	d := newMailDesk(t, map[string]any{"allowedSenders": []string{"*"}})
	d.box.Put("INBOX", mailtest.Mail("a", "Carol <carol@post.test>", "bot@home.test", "Hello bot", "x"))
	d.check()
	mail := d.mail("Hello bot")
	r, card := d.ask("email_reply", "allow_always", map[string]any{"mailId": mail.ID, "text": "Thanks, Carol!"})
	if card.Tool != "email_reply" || domain.Deref(card.Preview) != "carol@post.test" || card.Risk != domain.RiskMedium || r.IsError {
		t.Fatalf("card %+v, result %+v", card, r)
	}
	if r := d.call("email_reply", map[string]any{"mailId": mail.ID, "text": "One more thing."}); r.IsError || len(d.srv.Got()) != 2 {
		t.Fatalf("the rule does not hold: %+v", r)
	}
}

func TestEmailSendDenied(t *testing.T) {
	d := newMailDesk(t, nil)
	r, _ := d.ask("email_send", "deny", map[string]any{"to": []string{"zed@post.test"}, "subject": "Hi", "text": "Hello"})
	if !strings.Contains(r.Content[0].Text, "did not allow") || len(d.srv.Got()) != 0 {
		t.Fatalf("%+v, sent %d", r, len(d.srv.Got()))
	}
}

func TestEmailChangedOnTheCard(t *testing.T) {
	d := newMailDesk(t, nil)
	send := d.tool(d.bot, "email_send", map[string]any{"to": []string{"zed@post.test"}, "subject": "Hi", "text": "Hello", "reason": "You asked me to"})
	ap := d.pending()
	if ap.Editable != "email" || ap.Reason != "You asked me to" || strings.Contains(string(ap.Input), "reason") || !strings.Contains(string(ap.Input), `"from":"me@home.test"`) {
		t.Fatalf("card %+v %s", ap.ApprovalDetails, ap.Input)
	}
	d.do("POST", "/api/approvals/"+ap.ID, map[string]any{"decision": "allow_once",
		"email": map[string]any{"from": "ceo@post.test", "to": []string{"Yan <yan@post.test>"}, "cc": []string{"zed@post.test"}, "subject": "Hi both", "text": "Hello you two"}}, 200, nil)
	out := (<-send).Content[0].Text
	got := d.srv.Got()
	if len(got) != 1 {
		t.Fatalf("sent %d: %s", len(got), out)
	}
	raw := string(got[0].Raw)
	for _, want := range []string{"yan@post.test", "Cc: <zed@post.test>", "Subject: Hi both", "Hello you two", "me@home.test"} {
		if !strings.Contains(raw, want) {
			t.Errorf("no %q in\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "ceo@") || !strings.Contains(out, "The user changed the email") || !strings.Contains(out, "Hello you two") {
		t.Fatalf("bot was told %q, sent\n%s", out, raw)
	}
}

func TestTelegramCardShowsTheWholeMail(t *testing.T) {
	d := newMailDesk(t, nil)
	d.linkedTelegram(d.bot, map[string]any{"sendApprovals": true})
	d.tool(d.bot, "email_send", map[string]any{"to": "zed@example.org", "subject": "The offer", "text": "We pay 900 euros."})
	waitFor(t, "the card", func() bool { return d.tg.got(chat, "zed@example.org") == 1 })
	if d.tg.got(chat, "Subject: The offer") != 1 || d.tg.got(chat, "We pay 900 euros.") != 1 {
		t.Fatalf("%+v", d.tg.sentTo(chat))
	}
}

func TestEmailToolsNeedAChannel(t *testing.T) {
	h := newMailDesk(t, nil)
	other := h.createBot("Other", nil)
	ts, err := h.app.Tools.ToolsFor(context.Background(), other.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range ts {
		if strings.HasPrefix(tl.Name, "email_") {
			t.Fatal("email tool for a bot without a channel")
		}
	}
}

func TestMailAfterABackup(t *testing.T) {
	for _, move := range []bool{true, false} {
		t.Run(fmt.Sprintf("move %v", move), func(t *testing.T) {
			d := newMailDesk(t, map[string]any{"allowedSenders": []string{"*"}, "move": move})
			ctx := context.Background()
			key := "channel:" + d.ch.ID
			backup, err := d.app.Store.Setting(ctx, key)
			if err != nil {
				t.Fatal(err)
			}
			d.box.Put("INBOX", mailtest.Mail("a", "a@post.test", "bot@home.test", "Answered", "x"))
			d.check()
			d.mail("Answered")
			d.app.Channels.Close()

			if err := d.app.Store.SetSetting(ctx, key, backup); err != nil {
				t.Fatal(err)
			}
			if err := channels.AfterBackup(ctx, d.app.Store); err != nil {
				t.Fatal(err)
			}
			d.box.Put("INBOX", mailtest.Mail("b", "b@post.test", "bot@home.test", "Not answered", "x"))
			s := restarted(t, d.harness)
			for range 2 {
				if res, err := s.Test(ctx, d.ch.ID); err != nil || !res.OK {
					t.Fatalf("%+v %v", res, err)
				}
			}
			want := []string{"Answered"}
			if move {
				want = append(want, "Not answered")
			}
			if got := d.subjects(); !slices.Equal(got, want) {
				t.Fatalf("the bot has %v, want %v", got, want)
			}
		})
	}
}

func restarted(t *testing.T, h *harness) *channels.Service {
	t.Helper()
	s := channels.New(channels.Deps{Store: h.app.Store, Bus: h.app.Bus, Engine: h.app.Engine, Approvals: h.app.Approvals,
		Files: h.app.Files, Mail: h.app.Mail, Log: h.app.Opts.Log, TelegramURL: h.tg.srv.URL, AppOnline: h.app.Apple.AppOnline})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
