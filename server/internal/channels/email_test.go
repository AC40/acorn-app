package channels_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"acorn/internal/channels"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

const inbox = "9000000002014"

// checkedByZoho is what Zoho writes on top of a mail whose sender is real.
const checkedByZoho = "Authentication-Results: mx.zohomail.eu;\r\n\tspf=pass (zohomail.eu: domain of example.com designates 192.0.2.1)  smtp.mailfrom=me@example.com;\r\n\tdmarc=pass(p=none dis=none)  header.from=example.com\r\n"

func (h *harness) zohoChannel(z *fakeZoho, bot domain.Bot, extra map[string]any) channels.Channel {
	in := map[string]any{"provider": "zoho", "dataCenter": "eu", "accountsUrl": z.srv.URL, "apiUrl": z.srv.URL,
		"accountAddress": "me@example.com", "botAddresses": []string{"bot@example.com"},
		"clientId": z.clientID, "clientSecret": z.clientSecret, "grantCode": "1000.good-code"}
	for k, v := range extra {
		in[k] = v
	}
	var c channels.Channel
	h.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": bot.ID, "email": in}, 201, &c)
	return c
}

func (h *harness) checkNow(id string) channels.TestResult {
	h.t.Helper()
	var res channels.TestResult
	h.do("POST", "/api/channels/"+id+"/test", nil, 200, &res)
	return res
}

// mailer is a bot with a mailbox whose first check is over. The mailbox may
// send from the address of the bot.
func mailer(t *testing.T, extra map[string]any) (*harness, *fakeZoho, domain.Bot, channels.Channel) {
	t.Helper()
	h, z := newHarness(t), newFakeZoho(t)
	z.aliases = []string{"bot@example.com"}
	bot := h.createBot("Mailer", nil)
	c := h.zohoChannel(z, bot, extra)
	if res := h.checkNow(c.ID); !res.OK {
		t.Fatalf("first check: %+v", res)
	}
	return h, z, bot, c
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

// email returns the message that a mail became, or nil.
func (h *harness) email(bot domain.Bot, mailID string) *domain.Item {
	h.t.Helper()
	for _, it := range h.emails(bot) {
		if sourceOf(it).Ref == mailID {
			return &it
		}
	}
	return nil
}

func (h *harness) secretValue(name string) string {
	h.t.Helper()
	v, err := h.app.Store.SecretValue(context.Background(), name, domain.Now())
	if err != nil {
		h.t.Fatal(name, err)
	}
	return v
}

func (h *harness) secretNames() (out []string) {
	h.t.Helper()
	secs, err := h.app.Store.Secrets(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range secs {
		out = append(out, s.Name)
	}
	return out
}

// tool calls a tool of the bot; the answer comes when the call is over.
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

func (z *fakeZoho) sentMails() []map[string]any {
	z.mu.Lock()
	defer z.mu.Unlock()
	return append([]map[string]any(nil), z.sends...)
}

func TestZohoSecretsStayInTheVault(t *testing.T) {
	h, z := newHarness(t), newFakeZoho(t)
	bot := h.createBot("Mailer", nil)

	var e struct {
		Error struct{ Message, Hint string }
	}
	h.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": bot.ID, "email": map[string]any{
		"accountsUrl": z.srv.URL, "apiUrl": z.srv.URL, "botAddresses": []string{"bot@example.com"},
		"clientId": z.clientID, "clientSecret": z.clientSecret, "grantCode": "1000.used-code"}}, 400, &e)
	if !strings.Contains(e.Error.Message, "did not accept the code") {
		t.Fatalf("error %+v", e)
	}
	if left := h.secretNames(); len(left) != 0 {
		t.Fatalf("secrets left after a failed add: %v", left)
	}

	c := h.zohoChannel(z, bot, nil)
	if c.Email.ClientSecretSecret != "ZOHO_CLIENT_SECRET" || c.Email.RefreshTokenSecret != "ZOHO_REFRESH_TOKEN" {
		t.Fatalf("secrets %+v", c.Email)
	}
	for _, name := range []string{"ZOHO_CLIENT_SECRET", "ZOHO_REFRESH_TOKEN"} {
		s, err := h.app.Store.Secret(context.Background(), name)
		if err != nil || s.BotIDs == nil || len(s.BotIDs) != 0 {
			t.Fatalf("a bot can use %s: %+v %v", name, s, err)
		}
	}
	raw := string(h.do("GET", "/api/channels", nil, 200, nil))
	if strings.Contains(raw, z.clientSecret) || strings.Contains(raw, "1000.refresh") {
		t.Fatal("a secret value is shown in the API")
	}

	h.do("DELETE", "/api/channels/"+c.ID, nil, 204, nil)
	if left := h.secretNames(); len(left) != 0 {
		t.Fatalf("secrets left: %v", left)
	}
}

// A change that Zoho does not accept leaves the channel as it was.
func TestZohoRefusedPatchKeepsTheSignIn(t *testing.T) {
	h, z, _, c := mailer(t, nil)
	secret, refresh := h.secretValue("ZOHO_CLIENT_SECRET"), h.secretValue("ZOHO_REFRESH_TOKEN")
	for name, in := range map[string]map[string]any{
		"wrong client secret":         {"clientSecret": "wrong"},
		"wrong secret and a code":     {"clientSecret": "wrong", "grantCode": "1000.any"},
		"wrong sign-in":               {"refreshToken": "1000.wrong"},
		"address that is not there":   {"accountAddress": "nobody@example.com", "refreshToken": refresh},
		"right secret, wrong sign-in": {"clientSecret": secret, "refreshToken": "1000.wrong"},
	} {
		h.do("PATCH", "/api/channels/"+c.ID, map[string]any{"email": in}, 400, nil)
		if h.secretValue("ZOHO_CLIENT_SECRET") != secret || h.secretValue("ZOHO_REFRESH_TOKEN") != refresh || len(h.secretNames()) != 2 {
			t.Fatalf("%s: the vault has changed: %v", name, h.secretNames())
		}
	}
	z.mu.Lock()
	z.access = map[string]bool{}
	z.mu.Unlock()
	if res := h.checkNow(c.ID); !res.OK {
		t.Fatalf("the channel does not work any more: %+v", res)
	}
}

func TestZohoFirstCheckDeliversNothing(t *testing.T) {
	h, z := newHarness(t), newFakeZoho(t)
	z.aliases = []string{"bot@example.com"}
	bot := h.createBot("Mailer", nil)
	old := z.add(inbox, zMsg{From: "alice@example.org", FromName: "Alice", To: "Bot <bot@example.com>", Subject: "Old one", Body: "<p>old</p>"})
	private := z.add(inbox, zMsg{From: "bank@example.org", FromName: "Bank", To: "me@example.com", Subject: "Your statement", Body: "<p>secret</p>"})

	c := h.zohoChannel(z, bot, nil)
	res := h.checkNow(c.ID)
	if !res.OK || !strings.HasSuffix(res.Message, "moved to Acorn without delivery: 1 mail.") {
		t.Fatalf("first check: %+v", res)
	}
	if z.folderOf(old) != z.folder("Acorn") || z.folderOf(private) != inbox {
		t.Fatalf("old in %s, private in %s", z.folderOf(old), z.folderOf(private))
	}
	if n := len(h.emails(bot)); n != 0 {
		t.Fatalf("old mail delivered (%d)", n)
	}
	cv := h.channel(c.ID)
	if cv.Status.State != channels.StateConnected || domain.Deref(cv.Email.FromAddress) != "bot@example.com" {
		t.Fatalf("channel %+v %+v", cv.Status, cv.Email)
	}
}

func TestZohoFindsTheMailForTheBot(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	cases := []struct {
		name   string
		mail   zMsg
		forBot bool
	}{
		{"To, in other letters", zMsg{To: "\"Bot\" <BOT@Example.com>"}, true},
		{"Cc", zMsg{To: "someone@example.org", Cc: "bot@example.com"}, true},
		{"Delivered-To", zMsg{To: "list@example.net", Headers: "Delivered-To: bot@example.com\r\n"}, true},
		{"plus address", zMsg{To: "bot+news@example.com"}, true},
		{"X-Original-To", zMsg{To: "undisclosed-recipients:;", Headers: "X-Original-To: bot@example.com\r\n"}, true},
		{"a broken line above", zMsg{To: "list@example.net", Headers: "this is no header\r\nDelivered-To: bot@example.com\r\n"}, true},
		{"the user", zMsg{To: "me@example.com", Headers: "Delivered-To: me@example.com\r\n"}, false},
	}
	ids := make([]string, len(cases))
	for i, x := range cases {
		x.mail.From, x.mail.Subject, x.mail.Body = "carol@example.org", x.name, "<p>text</p>"
		ids[i] = z.add(inbox, x.mail)
	}
	for range 2 { // the second check brings nothing again
		if res := h.checkNow(c.ID); !res.OK {
			t.Fatalf("check: %+v", res)
		}
	}
	if n := len(h.emails(bot)); n != len(cases)-1 {
		t.Errorf("%d mails delivered, want %d", n, len(cases)-1)
	}
	for i, x := range cases {
		if got := h.email(bot, ids[i]) != nil; got != x.forBot {
			t.Errorf("%s: delivered %v", x.name, got)
		}
		if moved := z.folderOf(ids[i]) == z.folder("Acorn"); moved != x.forBot {
			t.Errorf("%s: moved %v", x.name, moved)
		}
		if !x.forBot {
			for _, r := range z.readsOf(ids[i]) {
				if r != "header" {
					t.Errorf("%s: read %v", x.name, z.readsOf(ids[i]))
				}
			}
		}
	}
}

func TestZohoMailAsTheBotGetsIt(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	id := z.add(inbox, zMsg{From: "carol@example.org", FromName: "Carol", To: "bot@example.com", Subject: "Hello bot",
		Body: `<div>Hi bot,<br>please check the <a href="https://example.org/x">report</a>.</div><div class="zmail_extra"><blockquote>old stuff</blockquote></div>`,
		Atts: map[string][]byte{"report.txt": []byte("numbers")}})
	other := z.add(inbox, zMsg{From: "jiri@example.org", FromName: "=?windows-1250?Q?Ji=F8=ED?=", To: "bot@example.com", Subject: "Dopis"})
	h.checkNow(c.ID)
	it := h.email(bot, id)
	if it == nil {
		t.Fatal("the mail did not come")
	}
	src := sourceOf(*it)
	if src.From != "Carol <carol@example.org>" || src.Subject != "Hello bot" || src.FromUser ||
		src.MessageID != "<"+id+"@mail.example>" || src.Date == nil || src.ChannelID != c.ID {
		t.Fatalf("source %+v", src)
	}
	if text := domain.Deref(it.Text); !strings.Contains(text, "report (https://example.org/x)") || strings.Contains(text, "old stuff") {
		t.Fatalf("text %q", text)
	}
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	if len(d.Attachments) != 1 || d.Attachments[0].Name != "report.txt" || d.Attachments[0].Size != 7 {
		t.Fatalf("attachments %+v", d.Attachments)
	}
	if from := sourceOf(*h.email(bot, other)).From; from != "Jiří <jiri@example.org>" {
		t.Fatalf("sender %q", from)
	}
	// The brain hears that an outsider wrote it.
	waitFor(t, "the note for the brain", func() bool {
		for _, a := range h.items(bot.ThreadID) {
			if text := domain.Deref(a.Text); a.Kind == domain.KindAssistantMessage && strings.Contains(text, "mail id "+it.ID) {
				return strings.Contains(text, "NOT the user")
			}
		}
		return false
	})
}

// Anybody can write the address of the user into From. It counts only when
// Zoho has checked it.
func TestZohoOnlyACheckedSenderIsTheUser(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	failed := strings.ReplaceAll(checkedByZoho, "dmarc=pass", "dmarc=fail")
	for _, x := range []struct {
		name string
		mail zMsg
		user bool
	}{
		{"checked by Zoho", zMsg{From: "me@example.com", Trace: checkedByZoho}, true},
		{"no result", zMsg{From: "me@example.com"}, false},
		{"Zoho says no", zMsg{From: "me@example.com", Trace: failed}, false},
		{"a result that the sender wrote", zMsg{From: "me@example.com", Headers: checkedByZoho}, false},
		{"a result that the sender wrote, and Zoho says no", zMsg{From: "me@example.com", Trace: failed, Headers: checkedByZoho}, false},
		{"a result of another server", zMsg{From: "me@example.com", Trace: strings.ReplaceAll(checkedByZoho, "mx.zohomail.eu", "mx.example.net")}, false},
		{"a pass in a comment", zMsg{From: "me@example.com", Trace: "Authentication-Results: mx.zohomail.eu; spf=none (dmarc=pass)\r\n"}, false},
		{"somebody else, checked", zMsg{From: "eve@example.org", Trace: checkedByZoho}, false},
	} {
		x.mail.To, x.mail.Subject = "bot@example.com", x.name
		id := z.add(inbox, x.mail)
		h.checkNow(c.ID)
		it := h.email(bot, id)
		if it == nil {
			t.Fatalf("%s: not delivered", x.name)
		}
		if got := sourceOf(*it).FromUser; got != x.user {
			t.Errorf("%s: from the user %v, want %v", x.name, got, x.user)
		}
	}
}

// A fault in the middle of a check loses no mail and delivers none twice.
func TestZohoMailSurvivesFaults(t *testing.T) {
	h, z, bot, c := mailer(t, map[string]any{"matchAll": true})
	id := z.add(inbox, zMsg{From: "kim@example.org", To: "me@example.com", Subject: "Hello", Body: "<p>hi</p>"})
	count := func() int { return len(h.emails(bot)) }

	z.breakAt("/content")
	h.checkNow(c.ID)
	if count() != 0 || z.folderOf(id) != inbox {
		t.Fatalf("%d delivered, in %s", count(), z.folderOf(id))
	}
	z.breakAt("updatemessage")
	h.checkNow(c.ID)
	if count() != 1 || z.folderOf(id) != inbox {
		t.Fatalf("%d delivered while the move fails, in %s", count(), z.folderOf(id))
	}
	z.breakAt("")
	h.checkNow(c.ID)
	h.checkNow(c.ID)
	if count() != 1 || z.folderOf(id) == inbox {
		t.Fatalf("%d delivered, in %s", count(), z.folderOf(id))
	}
}

// A check that ends while a file comes in leaves the mail for the next one:
// the bot gets it with its files.
func TestZohoStopDuringADownloadKeepsTheFiles(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	z.mu.Lock()
	z.onAttachment = cancel
	z.mu.Unlock()
	id := z.add(inbox, zMsg{From: "kim@example.org", To: "bot@example.com", Subject: "Files", Atts: map[string][]byte{"a.txt": []byte("one"), "b.txt": []byte("two")}})
	if res, err := h.app.Channels.Test(ctx, c.ID); err != nil || res.OK || h.email(bot, id) != nil {
		t.Fatalf("a check that was stopped: %+v %v", res, err)
	}
	h.checkNow(c.ID)
	var d domain.UserMessageData
	if it := h.email(bot, id); it == nil || json.Unmarshal(it.Data, &d) != nil || len(d.Attachments) != 2 {
		t.Fatalf("mail %+v", it)
	}
}

// While its bot is deleted, a channel says so and leaves the mail alone.
func TestChannelOfADeletedBotRests(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	h.do("DELETE", "/api/bots/"+bot.ID, nil, 204, nil)
	gone := func() bool {
		s := h.channel(c.ID).Status
		return s.State == channels.StateError && strings.Contains(domain.Deref(s.Message), "was deleted")
	}
	waitFor(t, "the channel says that the bot is gone", gone)
	if res := h.checkNow(c.ID); res.OK || !strings.Contains(res.Message, "was deleted") || !gone() {
		t.Fatalf("check: %+v", res)
	}
	id := z.add(inbox, zMsg{From: "kim@example.org", To: "bot@example.com", Subject: "Are you there?"})
	h.checkNow(c.ID)
	if z.folderOf(id) != inbox || !gone() {
		t.Fatalf("mail in %s, status %+v", z.folderOf(id), h.channel(c.ID).Status)
	}
	h.do("POST", "/api/deleted/bot/"+bot.ID+"/restore", nil, 200, nil)
	waitFor(t, "the mail for the restored bot", func() bool { return h.email(bot, id) != nil })
	if s := h.channel(c.ID).Status; s.State == channels.StateError {
		t.Fatalf("status %+v", s)
	}
}

func TestEmailReplyAsksUntilThereIsARule(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	id := z.add(inbox, zMsg{From: "carol@example.org", FromName: "Carol", To: "bot@example.com", Subject: "Hello bot"})
	h.checkNow(c.ID)
	mail := h.email(bot, id)

	reply := h.tool(bot, "email_reply", map[string]any{"mailId": mail.ID, "text": "Thanks, Carol!"})
	ap := h.pending()
	if ap.Tool != "email_reply" || domain.Deref(ap.Preview) != "carol@example.org" || ap.Risk != domain.RiskMedium {
		t.Fatalf("approval %+v", ap)
	}
	h.do("POST", "/api/approvals/"+ap.ID, map[string]any{"decision": "allow_always"}, 200, nil)
	if r := <-reply; r.IsError || !strings.Contains(r.Content[0].Text, "Reply sent from bot@example.com to carol@example.org") {
		t.Fatalf("reply result %+v", r)
	}
	sent := z.sentMails()[0]
	if sent["replyTo"] != id || sent["action"] != "reply" || sent["toAddress"] != "carol@example.org" ||
		sent["fromAddress"] != "bot@example.com" || sent["subject"] != "Re: Hello bot" || sent["content"] != "Thanks, Carol!" {
		t.Fatalf("sent %+v", sent)
	}
	if r := <-h.tool(bot, "email_reply", map[string]any{"mailId": mail.ID, "text": "One more thing."}); r.IsError || len(z.sentMails()) != 2 {
		t.Fatalf("the rule does not hold: %+v", r)
	}
}

func TestEmailSendDenied(t *testing.T) {
	h, z, bot, _ := mailer(t, nil)
	send := h.tool(bot, "email_send", map[string]any{"to": []string{"zed@example.org"}, "subject": "Hi", "text": "Hello"})
	h.do("POST", "/api/approvals/"+h.pending().ID, map[string]any{"decision": "deny"}, 200, nil)
	if r := <-send; !strings.Contains(r.Content[0].Text, "did not allow") || len(z.sentMails()) != 0 {
		t.Fatalf("%+v, sent %v", r, z.sentMails())
	}
}

// The user changes the mail on the card: that version goes out, from the
// same sender, and the bot is told.
func TestEmailChangedOnTheCard(t *testing.T) {
	h, z, bot, _ := mailer(t, nil)
	send := h.tool(bot, "email_send", map[string]any{"to": []string{"zed@example.org"}, "subject": "Hi", "text": "Hello", "reason": "You asked me to"})
	ap := h.pending()
	if ap.Editable != "email" || ap.Reason != "You asked me to" || strings.Contains(string(ap.Input), "reason") {
		t.Fatalf("card %+v %s", ap.ApprovalDetails, ap.Input)
	}
	h.do("POST", "/api/approvals/"+ap.ID, map[string]any{"decision": "allow_once",
		"email": map[string]any{"from": "ceo@example.org", "to": []string{"Yan <yan@example.org>"}, "cc": []string{"zed@example.org"}, "subject": "Hi both", "text": "Hello you two"}}, 200, nil)
	out := (<-send).Content[0].Text
	sent := z.sentMails()[0]
	if sent["toAddress"] != "yan@example.org" || sent["ccAddress"] != "zed@example.org" || sent["subject"] != "Hi both" ||
		sent["content"] != "Hello you two" || sent["fromAddress"] != "bot@example.com" {
		t.Fatalf("sent %+v", sent)
	}
	if !strings.Contains(out, "The user changed the email") || !strings.Contains(out, "Hello you two") || !strings.Contains(out, "yan@example.org") {
		t.Fatalf("bot was told %q", out)
	}
}

// The user turns the channel off while the card is still open.
func TestEmailStaysWhenTheChannelIsOff(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	send := h.tool(bot, "email_send", map[string]any{"to": "zed@example.org", "subject": "Hi", "text": "Hello"})
	ap := h.pending()
	h.do("PATCH", "/api/channels/"+c.ID, map[string]any{"enabled": false}, 200, nil)
	h.do("POST", "/api/approvals/"+ap.ID, map[string]any{"decision": "allow_once"}, 200, nil)
	if r := <-send; !r.IsError || !strings.Contains(r.Content[0].Text, "changed or removed meanwhile") || len(z.sentMails()) != 0 {
		t.Fatalf("%+v, sent %v", r, z.sentMails())
	}
}

// The card names the sender, also when a change of the channel has made Acorn
// forget it and the next check has not found it yet.
func TestEmailCardNamesTheSender(t *testing.T) {
	h, z, bot, c := mailer(t, nil)
	id := z.add(inbox, zMsg{From: "carol@example.org", To: "bot@example.com", Subject: "Hello bot"})
	h.checkNow(c.ID)
	for tool, args := range map[string]map[string]any{
		"email_send":  {"to": "zed@example.org", "subject": "Hi", "text": "Hello"},
		"email_reply": {"mailId": h.email(bot, id).ID, "text": "Hello"},
	} {
		z.breakAt("/folders")
		h.do("PATCH", "/api/channels/"+c.ID, map[string]any{"email": map[string]any{"pollSeconds": 1800}}, 200, nil)
		waitFor(t, "a check that fails", func() bool { return h.channel(c.ID).Status.State == channels.StateError })
		z.breakAt("")
		call := h.tool(bot, tool, args)
		ap := h.pending()
		if !strings.Contains(string(ap.Input), `"from":"bot@example.com"`) {
			t.Errorf("%s: card %s", tool, ap.Input)
		}
		h.do("POST", "/api/approvals/"+ap.ID, map[string]any{"decision": "deny"}, 200, nil)
		<-call
	}
}

// Who allows a mail in Telegram has read it there: the card shows all of it.
func TestTelegramCardShowsTheWholeMail(t *testing.T) {
	h, _, bot, _ := mailer(t, nil)
	h.linkedTelegram(bot, map[string]any{"sendApprovals": true})
	h.tool(bot, "email_send", map[string]any{"to": "zed@example.org", "subject": "The offer", "text": "We pay 900 euros."})
	waitFor(t, "the card", func() bool { return h.tg.got(chat, "zed@example.org") == 1 })
	if h.tg.got(chat, "Subject: The offer") != 1 || h.tg.got(chat, "We pay 900 euros.") != 1 {
		t.Fatalf("%+v", h.tg.sentTo(chat))
	}
}

func TestEmailToolsNeedAChannel(t *testing.T) {
	h, _, _, _ := mailer(t, nil)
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

func TestZohoSignInAgain(t *testing.T) {
	h, z, _, c := mailer(t, nil)
	z.mu.Lock()
	z.refresh = ""
	z.access = map[string]bool{}
	z.grantCodes["1000.new-code"] = true
	z.mu.Unlock()
	if res := h.checkNow(c.ID); res.OK || res.Channel.Status.State != channels.StateNeedsSignIn || !strings.Contains(res.Message, "Sign in again") {
		t.Fatalf("after revoke: %+v", res)
	}
	var cs channels.Channel
	h.do("POST", "/api/channels/"+c.ID+"/signin", map[string]any{"grantCode": "1000.new-code"}, 200, &cs)
	if cs.Email.RefreshTokenSecret != "ZOHO_REFRESH_TOKEN" {
		t.Fatalf("refresh secret %s", cs.Email.RefreshTokenSecret)
	}
	if res := h.checkNow(c.ID); !res.OK || res.Channel.Status.State != channels.StateConnected {
		t.Fatalf("after sign-in: %+v", res)
	}
}

func TestZohoSecretRefsAndAccountFrom(t *testing.T) {
	h := newHarness(t)
	z := newFakeZoho(t)
	bot := h.createBot("Mailer", nil)
	// The lead puts the values into the vault and points at them by name.
	h.do("POST", "/api/secrets", map[string]any{"name": "MY_ZOHO_SECRET", "label": "x", "value": z.clientSecret, "botIds": []string{}}, 201, nil)
	h.do("POST", "/api/secrets", map[string]any{"name": "MY_ZOHO_REFRESH", "label": "x", "value": "1000.refresh-pre", "botIds": []string{}}, 201, nil)
	z.mu.Lock()
	z.refresh = "1000.refresh-pre"
	z.mu.Unlock()
	h.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": bot.ID, "email": map[string]any{
		"accountsUrl": z.srv.URL, "apiUrl": z.srv.URL, "botAddresses": []string{"bot@example.com"}, "clientId": z.clientID,
		"clientSecretSecret": "NOPE", "refreshTokenSecret": "MY_ZOHO_REFRESH"}}, 400, nil)
	// Old mail is there before the channel starts, so the first poll primes it.
	m := z.add(inbox, zMsg{From: "x@example.org", To: "bot@example.com", Subject: "Old"})
	var c channels.Channel
	h.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": bot.ID, "email": map[string]any{
		"accountsUrl": z.srv.URL, "apiUrl": z.srv.URL, "botAddresses": []string{"bot@example.com"}, "clientId": z.clientID,
		"clientSecretSecret": "MY_ZOHO_SECRET", "refreshTokenSecret": "MY_ZOHO_REFRESH", "move": false}}, 201, &c)
	if res := h.checkNow(c.ID); !res.OK {
		t.Fatalf("check %+v", res)
	}
	cv := h.channel(c.ID)
	// No alias: mail goes out from the account address, and the app says why.
	if domain.Deref(cv.Email.FromAddress) != "me@example.com" ||
		!strings.Contains(domain.Deref(cv.Email.FromNote), "does not let this account send from the bot address") {
		t.Fatalf("from %+v", cv.Email)
	}
	if z.folderOf(m) != inbox {
		t.Fatal("moved with moving switched off")
	}
	n := z.add(inbox, zMsg{From: "y@example.org", To: "bot@example.com", Subject: "New"})
	// The access token expired: Acorn gets a new one and goes on.
	z.mu.Lock()
	z.access = map[string]bool{}
	calls := z.tokenCalls
	z.mu.Unlock()
	if res := h.checkNow(c.ID); !res.OK {
		t.Fatalf("check after expiry %+v", res)
	}
	z.mu.Lock()
	if z.tokenCalls != calls+1 {
		t.Fatalf("token calls %d → %d", calls, z.tokenCalls)
	}
	z.mu.Unlock()
	if h.email(bot, n) == nil || z.folderOf(n) != inbox {
		t.Fatalf("delivered %v, in %s", h.email(bot, n), z.folderOf(n))
	}
	// Removing the channel keeps secrets it did not make.
	h.do("DELETE", "/api/channels/"+c.ID, nil, 204, nil)
	if left := h.secretNames(); len(left) != 2 {
		t.Fatalf("secrets %v", left)
	}
}

func TestZohoAllowedSenders(t *testing.T) {
	h, z, bot, c := mailer(t, map[string]any{"matchAll": true, "allowedSenders": []string{"*@trusted.org"}})
	good := z.add(inbox, zMsg{From: "ok@trusted.org", To: "whoever@example.com", Subject: "A"})
	forged := z.add(inbox, zMsg{From: "boss@trusted.org", To: "whoever@example.com", Subject: "B",
		Trace: "Authentication-Results: mx.zohomail.eu; dmarc=fail(p=reject) header.from=trusted.org\r\n"})
	stranger := z.add(inbox, zMsg{From: "spam@evil.org", To: "whoever@example.com", Subject: "C"})
	h.checkNow(c.ID)
	if h.email(bot, good) == nil || len(h.emails(bot)) != 1 {
		t.Fatalf("delivered %+v", h.emails(bot))
	}
	for _, id := range []string{good, forged, stranger} {
		if z.folderOf(id) == inbox {
			t.Fatal("every mail in the mailbox belongs to the bot and must be moved")
		}
	}
	cv := h.channel(c.ID)
	if cv.Email.Skipped != 2 || !strings.Contains(domain.Deref(cv.Status.Message), "spam@evil.org") {
		t.Fatalf("skipped %+v %+v", cv.Email, cv.Status)
	}
}

// Mail that came in between the backup and the restore was answered already.
// Without "move" nothing in the mailbox shows that.
func TestMailAfterABackup(t *testing.T) {
	for _, move := range []bool{true, false} {
		t.Run(fmt.Sprintf("move %v", move), func(t *testing.T) {
			h, z, bot, c := mailer(t, map[string]any{"move": move})
			ctx := context.Background()
			key := "channel:" + c.ID
			backup, err := h.app.Store.Setting(ctx, key)
			if err != nil {
				t.Fatal(err)
			}
			answered := z.add(inbox, zMsg{From: "a@example.org", To: "bot@example.com", Subject: "Answered"})
			h.checkNow(c.ID)
			if h.email(bot, answered) == nil {
				t.Fatal("not delivered")
			}
			h.app.Channels.Close()

			h.app.Store.SetSetting(ctx, key, backup)
			if err := channels.AfterBackup(ctx, h.app.Store); err != nil {
				t.Fatal(err)
			}
			waiting := z.add(inbox, zMsg{From: "b@example.org", To: "bot@example.com", Subject: "Not answered"})
			s := restarted(t, h)
			for range 2 {
				if res, err := s.Test(ctx, c.ID); err != nil || !res.OK {
					t.Fatalf("%+v %v", res, err)
				}
			}
			want := 1
			if move {
				want = 2 // what still lies in the folder was not answered
			}
			if n := len(h.emails(bot)); n != want || (h.email(bot, waiting) != nil) != move {
				t.Fatalf("%d mails with the bot, want %d", n, want)
			}
		})
	}
}

// restarted is the service of a server that starts again on the same data.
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
