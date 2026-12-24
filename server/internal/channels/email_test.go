package channels_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/channels"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

const (
	inbox = "9000000002014"
)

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
	var res channels.TestResult
	h.do("POST", "/api/channels/"+id+"/test", nil, 200, &res)
	return res
}

func emails(items []domain.Item) []domain.Item {
	var out []domain.Item
	for _, it := range userMessages(items) {
		if s := sourceOf(it); s != nil && s.Kind == "email" {
			out = append(out, it)
		}
	}
	return out
}

func TestZohoEmailChannel(t *testing.T) {
	h := newHarness(t)
	z := newFakeZoho(t)
	z.aliases = []string{"bot@example.com"}
	bot := h.createBot("Mailer", nil)
	ctx := context.Background()

	// Already in the inbox before the channel starts.
	old := z.add(inbox, zMsg{From: "alice@example.org", FromName: "Alice", To: "Bot <bot@example.com>", Subject: "Old one", Body: "<p>old</p>"})
	private := z.add(inbox, zMsg{From: "bank@example.org", FromName: "Bank", To: "me@example.com", Subject: "Your statement", Body: "<p>secret</p>"})

	// A wrong code is refused with a clear message, and nothing is kept.
	var e struct {
		Error struct{ Message, Hint string }
	}
	h.do("POST", "/api/channels", map[string]any{"kind": "email", "botId": bot.ID, "email": map[string]any{
		"accountsUrl": z.srv.URL, "apiUrl": z.srv.URL, "botAddresses": []string{"bot@example.com"},
		"clientId": z.clientID, "clientSecret": z.clientSecret, "grantCode": "1000.used-code"}}, 400, &e)
	if !strings.Contains(e.Error.Message, "did not accept the code") {
		t.Fatalf("error %+v", e)
	}
	if secs, _ := h.app.Store.Secrets(ctx); len(secs) != 0 {
		t.Fatalf("secrets left after a failed add: %d", len(secs))
	}

	c := h.zohoChannel(z, bot, nil)
	if c.Email.ClientSecretSecret != "ZOHO_CLIENT_SECRET" || c.Email.RefreshTokenSecret != "ZOHO_REFRESH_TOKEN" {
		t.Fatalf("secrets %+v", c.Email)
	}
	for _, name := range []string{"ZOHO_CLIENT_SECRET", "ZOHO_REFRESH_TOKEN"} {
		s, err := h.app.Store.Secret(ctx, name)
		if err != nil || s.BotIDs == nil || len(s.BotIDs) != 0 {
			t.Fatalf("secret %s: %+v %v", name, s, err)
		}
	}
	raw := string(h.do("GET", "/api/channels", nil, 200, nil))
	if strings.Contains(raw, z.clientSecret) || strings.Contains(raw, "1000.refresh") {
		t.Fatal("a secret value is shown in the API")
	}

	res := h.checkNow(c.ID)
	if !res.OK || !strings.Contains(res.Message, "1 mail that was already there was moved") {
		t.Fatalf("first check: %+v", res)
	}
	acornFolder := ""
	for _, f := range z.folders {
		if f.Name == "Acorn" {
			acornFolder = f.ID
		}
	}
	if acornFolder == "" {
		t.Fatal("the Acorn folder was not made")
	}
	if z.folderOf(old) != acornFolder || z.folderOf(private) != inbox {
		t.Fatalf("old in %s, private in %s", z.folderOf(old), z.folderOf(private))
	}
	if n := len(emails(h.items(bot.ThreadID))); n != 0 {
		t.Fatalf("old mail delivered (%d)", n)
	}
	cv := h.channel(c.ID)
	if cv.Status.State != channels.StateConnected || cv.Email.FromAddress == nil || *cv.Email.FromAddress != "bot@example.com" {
		t.Fatalf("channel %+v %+v", cv.Status, cv.Email)
	}

	// New mail: matched by To (case), Cc, Delivered-To, a plus address;
	// one mail is for the user only.
	byTo := z.add(inbox, zMsg{From: "carol@example.org", FromName: "Carol", To: "\"Bot\" <BOT@Example.com>", Subject: "Hello bot",
		Body: `<div>Hi bot,<br>please check the <a href="https://example.org/x">report</a>.</div><div class="zmail_extra"><blockquote>old stuff</blockquote></div>`,
		Atts: map[string][]byte{"report.txt": []byte("numbers")}})
	byCc := z.add(inbox, zMsg{From: "dave@example.org", FromName: "Dave", To: "someone@example.org", Cc: "bot@example.com", Subject: "Cc'd"})
	byDelivered := z.add(inbox, zMsg{From: "erin@example.org", FromName: "Erin", To: "list@example.net", Subject: "Via list",
		Headers: "Delivered-To: bot@example.com\r\n", Body: "Plain text\n\nOn Mon, 1 Dec 2026 Erin wrote:\n> quoted"})
	byPlus := z.add(inbox, zMsg{From: "frank@example.org", FromName: "Frank", To: "bot+news@example.com", Subject: "News"})
	byXOrig := z.add(inbox, zMsg{From: "gina@example.org", FromName: "Gina", To: "undisclosed-recipients:;", Subject: "Bcc",
		Headers: "X-Original-To: bot@example.com\r\n"})
	notForBot := z.add(inbox, zMsg{From: "harry@example.org", FromName: "Harry", To: "me@example.com", Subject: "Dinner?",
		Headers: "Delivered-To: me@example.com\r\n", Body: "<p>private</p>"})
	fromMe := z.add(inbox, zMsg{From: "me@example.com", FromName: "Me", To: "bot@example.com", Subject: "Task for you"})

	res = h.checkNow(c.ID)
	if !res.OK {
		t.Fatalf("check: %+v", res)
	}
	for _, id := range []string{byTo, byCc, byDelivered, byPlus, byXOrig, fromMe} {
		if z.folderOf(id) != acornFolder {
			t.Fatalf("mail %s not moved", id)
		}
	}
	if z.folderOf(notForBot) != inbox {
		t.Fatal("mail for the user was moved")
	}
	for _, r := range z.readsOf(notForBot) {
		if r != "header" {
			t.Fatalf("mail for the user was read: %v", z.readsOf(notForBot))
		}
	}
	if len(z.readsOf(private)) > 1 {
		t.Fatalf("private mail read again: %v", z.readsOf(private))
	}
	var got []domain.Item
	waitFor(t, "six emails", func() bool { got = emails(h.items(bot.ThreadID)); return len(got) == 6 })
	// By id, not by place: a message that waited moves to the end when its turn starts.
	i := slices.IndexFunc(got, func(it domain.Item) bool { return sourceOf(it).Ref == byTo })
	if i < 0 {
		t.Fatal("the first email is missing")
	}
	first := got[i]
	src := sourceOf(first)
	if src.From != "Carol <carol@example.org>" || src.Subject != "Hello bot" || src.Ref != byTo || src.FromUser ||
		src.MessageID != "<"+byTo+"@mail.example>" || src.Date == nil || src.ChannelID != c.ID {
		t.Fatalf("source %+v", src)
	}
	text := domain.Deref(first.Text)
	if !strings.Contains(text, "report (https://example.org/x)") || strings.Contains(text, "old stuff") {
		t.Fatalf("text %q", text)
	}
	var d domain.UserMessageData
	_ = json.Unmarshal(first.Data, &d)
	if len(d.Attachments) != 1 || d.Attachments[0].Name != "report.txt" || d.Attachments[0].Size != 7 {
		t.Fatalf("attachments %+v", d.Attachments)
	}
	for _, it := range got {
		s := sourceOf(it)
		if s.Subject == "Via list" && strings.Contains(domain.Deref(it.Text), "quoted") {
			t.Fatalf("quoted history kept: %q", domain.Deref(it.Text))
		}
		if s.Subject == "Task for you" && !s.FromUser {
			t.Fatal("mail from the mailbox owner not marked")
		}
	}
	// The brain is told it is an email from an outside sender.
	waitFor(t, "turns", func() bool {
		n := 0
		for _, it := range h.items(bot.ThreadID) {
			if it.Kind == domain.KindAssistantMessage {
				n++
			}
		}
		return n >= 6
	})
	foundNote := false
	for _, it := range h.items(bot.ThreadID) {
		if it.Kind == domain.KindAssistantMessage && strings.Contains(domain.Deref(it.Text), "mail id "+first.ID) &&
			strings.Contains(domain.Deref(it.Text), "NOT the user") {
			foundNote = true
		}
	}
	if !foundNote {
		t.Fatal("the brain did not get the email note")
	}
	// Nothing is delivered twice.
	h.checkNow(c.ID)
	time.Sleep(200 * time.Millisecond)
	if n := len(emails(h.items(bot.ThreadID))); n != 6 {
		t.Fatalf("delivered %d after a second check", n)
	}

	// email_reply asks; "Always allow" makes a rule for that recipient.
	call := func(tool string, args map[string]any) tools.Result {
		ts, err := h.app.Tools.ToolsFor(ctx, bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, tl := range ts {
			if tl.Name == tool {
				r, err := tl.Handler(ctx, tools.Call{BotID: bot.ID, Args: domain.MustJSON(args)})
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
		}
		t.Fatalf("no tool %s", tool)
		return tools.Result{}
	}
	decideNext := func(decision string) *domain.ApprovalRequest {
		var pending []domain.ApprovalRequest
		waitFor(t, "approval", func() bool {
			h.do("GET", "/api/approvals?state=pending", nil, 200, &pending)
			return len(pending) == 1
		})
		h.do("POST", "/api/approvals/"+pending[0].ID, map[string]any{"decision": decision}, 200, nil)
		return &pending[0]
	}
	var wg sync.WaitGroup
	var res1 tools.Result
	wg.Add(1)
	go func() {
		defer wg.Done()
		res1 = call("email_reply", map[string]any{"mailId": first.ID, "text": "Thanks, Carol!"})
	}()
	ap := decideNext("allow_always")
	wg.Wait()
	if ap.Tool != "email_reply" || domain.Deref(ap.Preview) != "carol@example.org" || ap.Risk != domain.RiskMedium {
		t.Fatalf("approval %+v", ap)
	}
	if res1.IsError || !strings.Contains(res1.Content[0].Text, "Reply sent from bot@example.com to carol@example.org") {
		t.Fatalf("reply result %+v", res1)
	}
	z.mu.Lock()
	sent := z.sends[0]
	z.mu.Unlock()
	if sent["replyTo"] != byTo || sent["action"] != "reply" || sent["toAddress"] != "carol@example.org" ||
		sent["fromAddress"] != "bot@example.com" || sent["subject"] != "Re: Hello bot" || sent["content"] != "Thanks, Carol!" {
		t.Fatalf("sent %+v", sent)
	}
	// Same recipient again: the rule allows it without a card.
	res2 := call("email_reply", map[string]any{"mailId": first.ID, "text": "One more thing."})
	if res2.IsError || !strings.Contains(res2.Content[0].Text, "Reply sent") {
		t.Fatalf("second reply %+v", res2)
	}
	// Another recipient asks again; Deny keeps the mail back.
	var res3 tools.Result
	wg.Add(1)
	go func() {
		defer wg.Done()
		res3 = call("email_send", map[string]any{"to": []string{"zed@example.org"}, "subject": "Hi", "text": "Hello"})
	}()
	decideNext("deny")
	wg.Wait()
	if !strings.Contains(res3.Content[0].Text, "did not allow") {
		t.Fatalf("denied send %+v", res3)
	}
	z.mu.Lock()
	if len(z.sends) != 2 {
		t.Fatalf("sends %d", len(z.sends))
	}
	z.mu.Unlock()
	// The user changes the mail on the card: that version goes out, from the
	// same sender, and the bot is told.
	wg.Add(1)
	go func() {
		defer wg.Done()
		res3 = call("email_send", map[string]any{"to": []string{"zed@example.org"}, "subject": "Hi", "text": "Hello", "reason": "You asked me to"})
	}()
	var open []domain.ApprovalRequest
	waitFor(t, "editable card", func() bool {
		h.do("GET", "/api/approvals?state=pending", nil, 200, &open)
		return len(open) == 1
	})
	if open[0].Editable != "email" || open[0].Reason != "You asked me to" || strings.Contains(string(open[0].Input), "reason") {
		t.Fatalf("card %+v %s", open[0].ApprovalDetails, open[0].Input)
	}
	h.do("POST", "/api/approvals/"+open[0].ID, map[string]any{"decision": "allow_once",
		"email": map[string]any{"from": "ceo@example.org", "to": []string{"Yan <yan@example.org>"}, "cc": []string{"zed@example.org"}, "subject": "Hi both", "text": "Hello you two"}}, 200, nil)
	wg.Wait()
	z.mu.Lock()
	sent = z.sends[len(z.sends)-1]
	z.mu.Unlock()
	if sent["toAddress"] != "yan@example.org" || sent["ccAddress"] != "zed@example.org" || sent["subject"] != "Hi both" ||
		sent["content"] != "Hello you two" || sent["fromAddress"] != "bot@example.com" {
		t.Fatalf("sent %+v", sent)
	}
	if out := res3.Content[0].Text; !strings.Contains(out, "The user changed the email") || !strings.Contains(out, "Hello you two") || !strings.Contains(out, "yan@example.org") {
		t.Fatalf("bot was told %q", out)
	}
	// A bot without an email channel has no email tools.
	other := h.createBot("Other", nil)
	ts, _ := h.app.Tools.ToolsFor(ctx, other.ID)
	for _, tl := range ts {
		if strings.HasPrefix(tl.Name, "email_") {
			t.Fatal("email tool for a bot without a channel")
		}
	}

	// The refresh token stops working: the channel asks to sign in again.
	z.mu.Lock()
	z.refresh = ""
	z.access = map[string]bool{}
	z.grantCodes["1000.new-code"] = true
	z.mu.Unlock()
	res = h.checkNow(c.ID)
	if res.OK || res.Channel.Status.State != channels.StateNeedsSignIn || !strings.Contains(res.Message, "Sign in again") {
		t.Fatalf("after revoke: %+v", res)
	}
	var cs channels.Channel
	h.do("POST", "/api/channels/"+c.ID+"/signin", map[string]any{"grantCode": "1000.new-code"}, 200, &cs)
	if cs.Email.RefreshTokenSecret != "ZOHO_REFRESH_TOKEN" {
		t.Fatalf("refresh secret %s", cs.Email.RefreshTokenSecret)
	}
	if res = h.checkNow(c.ID); !res.OK || res.Channel.Status.State != channels.StateConnected {
		t.Fatalf("after sign-in: %+v", res)
	}

	// Removing the channel removes the secrets it made.
	h.do("DELETE", "/api/channels/"+c.ID, nil, 204, nil)
	if secs, _ := h.app.Store.Secrets(ctx); len(secs) != 0 {
		t.Fatalf("secrets left: %d", len(secs))
	}
}

func TestZohoSecretRefsAndAccountFrom(t *testing.T) {
	h := newHarness(t)
	z := newFakeZoho(t)
	bot := h.createBot("Mailer", nil)
	ctx := context.Background()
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
	if cv.Email.FromAddress == nil || *cv.Email.FromAddress != "me@example.com" || cv.Email.FromNote == nil ||
		!strings.Contains(*cv.Email.FromNote, "does not let this account send from the bot address") {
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
	waitFor(t, "delivery", func() bool { return len(emails(h.items(bot.ThreadID))) == 1 })
	if z.folderOf(n) != inbox {
		t.Fatal("moved with moving switched off")
	}
	// Removing the channel keeps secrets it did not make.
	h.do("DELETE", "/api/channels/"+c.ID, nil, 204, nil)
	if secs, _ := h.app.Store.Secrets(ctx); len(secs) != 2 {
		t.Fatalf("secrets %d", len(secs))
	}
}

func TestZohoAllowedSendersAndMatchAll(t *testing.T) {
	h := newHarness(t)
	z := newFakeZoho(t)
	bot := h.createBot("Mailer", nil)
	c := h.zohoChannel(z, bot, map[string]any{"matchAll": true, "allowedSenders": []string{"*@trusted.org"}})
	h.checkNow(c.ID)
	a := z.add(inbox, zMsg{From: "ok@trusted.org", To: "whoever@example.com", Subject: "A"})
	b := z.add(inbox, zMsg{From: "spam@evil.org", To: "whoever@example.com", Subject: "B"})
	h.checkNow(c.ID)
	waitFor(t, "one delivery", func() bool { return len(emails(h.items(bot.ThreadID))) == 1 })
	if z.folderOf(a) == inbox || z.folderOf(b) == inbox {
		t.Fatal("every mail in the mailbox belongs to the bot and must be moved")
	}
	cv := h.channel(c.ID)
	if cv.Email.Skipped != 1 || cv.Status.Message == nil || !strings.Contains(*cv.Status.Message, "spam@evil.org") {
		t.Fatalf("skipped %+v %+v", cv.Email, cv.Status)
	}
}
