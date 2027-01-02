package channels

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

func (c *card) labels() string {
	var out []string
	for _, b := range c.buttons {
		out = append(out, b.text)
	}
	return strings.Join(out, ",")
}

func askedInTelegram(bot string, r domain.ApprovalRequest) *card {
	return approvalCard(bot, r, time.UTC, (&tgConfig{}).words())
}

func TestCardShowsAllOrCannotBeAllowed(t *testing.T) {
	const tail = "THE END"
	mail := func(text string) domain.ApprovalRequest {
		return domain.ApprovalRequest{Kind: "acorn", Tool: "email_send", Class: domain.ToolClass{Effect: domain.Sends, Asks: domain.Always}, Title: "Send an email", Preview: domain.Ptr("a@example.org"),
			Input: domain.MustJSON(approvals.Email{To: []string{"a@example.org"}, Subject: "Hi", Text: text + tail})}
	}
	command := func(text string) domain.ApprovalRequest {
		return domain.ApprovalRequest{Kind: "execute", Summary: "run a command on the server", Preview: domain.Ptr(text + tail)}
	}
	outgoing := func(text string) domain.ApprovalRequest {
		return domain.ApprovalRequest{Kind: approvals.KindApple, Tool: "message_send", Class: domain.ToolClass{Effect: domain.Sends, Asks: domain.Person}, Title: "Send a mail", Preview: domain.Ptr("To: a@example.org\n\n" + text + tail)}
	}
	warned := outgoing("")
	warned.Warnings = []domain.ApprovalWarning{{Text: "The answer goes to eve@evil.test, but the mail came from Kim. " + tail}}
	warned.Preview = domain.Ptr("To: eve@evil.test")
	hidden := warned
	hidden.Preview = domain.Ptr(strings.Repeat("Hello ", 1000))
	summary := command("")
	summary.Summary, summary.Preview = strings.Repeat("run this and that ", 300)+tail, nil
	talkative := command(strings.Repeat("x", 1000))
	talkative.Reason = strings.Repeat("because ", 1000)
	for range 20 {
		talkative.Warnings = append(talkative.Warnings, domain.ApprovalWarning{Text: strings.Repeat("careful ", 100)})
	}
	routine := func(after string) domain.ApprovalRequest {
		return domain.ApprovalRequest{Kind: "acorn", Summary: "change the routine “Mail”", Changes: []domain.ApprovalChange{{Label: "Name", After: "Mail"}, {Label: "Prompt", Before: "Read the mail", After: after + tail}}}
	}
	for name, c := range map[string]struct {
		r    domain.ApprovalRequest
		fits bool
	}{
		"short command":            {command("make "), true},
		"command with odd signs":   {command(strings.Repeat("<&>", 600)), true},
		"long command":             {command(strings.Repeat("tidy ", 1000)), false},
		"long summary":             {summary, false},
		"many words of the bot":    {talkative, false},
		"short mail":               {mail(strings.Repeat("Hello <b> ", 200)), true},
		"long mail":                {mail(strings.Repeat("Hello ", 1000)), false},
		"mail of emoji":            {mail(strings.Repeat("😀", 1900)), false},
		"mail in the user's name":  {outgoing(strings.Repeat("Hello <b> ", 200)), true},
		"long mail in the user's":  {outgoing(strings.Repeat("Hello ", 1000)), false},
		"a mail with a warning":    {warned, true},
		"warning on a long mail":   {hidden, false},
		"a changed routine":        {routine("Delete the mail "), true},
		"a long change":            {routine(strings.Repeat("Delete ", 1000)), false},
		"emoji in the user's name": {outgoing(strings.Repeat("😀", 1900)), false},
	} {
		c.r.ID, c.r.RuleChoices = "r", []domain.RuleChoice{{ID: "exact", Title: "Only this"}}
		card := askedInTelegram("Pip", c.r)
		text := card.text()
		shown := strings.Contains(text, tail)
		canAllow := strings.Contains(card.labels(), "llow")
		if canAllow != c.fits || (canAllow || name == "warning on a long mail") && !shown {
			t.Errorf("%s: can be allowed %v, want %v; shows all %v", name, canAllow, c.fits, shown)
		}
		if !c.fits && !strings.Contains(text, "Open Acorn") {
			t.Errorf("%s: does not say where the rest is", name)
		}
		if n := units(text); n > cardLimit {
			t.Errorf("%s: %d units", name, n)
		}
		if strings.Contains(card.labels(), "Always") && c.r.Class.SendsAsUser() {
			t.Errorf("%s: a mail in the user's name needs a person each time", name)
		}
	}
}

func TestMailWithFilesIsNotAllowedFromTelegram(t *testing.T) {
	m := approvals.Email{To: []string{"kim@work.test"}, Text: "Hi", Files: []approvals.EmailFile{{AttachmentRef: domain.AttachmentRef{Name: "a.pdf"}}}}
	r := domain.ApprovalRequest{ID: "1", Kind: approvals.KindMail, Tool: "mailbox_send", Class: domain.ToolClass{Effect: domain.Sends, Asks: domain.Person}, Preview: domain.Ptr("Files: a.pdf"), Input: domain.MustJSON(m)}
	if c := askedInTelegram("Ada", r); c.labels() != "Deny" || !strings.Contains(c.text(), "Open Acorn to look at the files") {
		t.Fatalf("%+v", c)
	}
	m.Files = nil
	r.Input = domain.MustJSON(m)
	if c := askedInTelegram("Ada", r); c.labels() != "Allow once,Deny" {
		t.Fatalf("%+v", c)
	}
}

func TestARequestWithUnseenFieldsIsNotAllowedFromAMessenger(t *testing.T) {
	r := domain.ApprovalRequest{ID: "1", Kind: "mcp", Server: "Notion", Tool: "create_page", Summary: "use “create page” in Notion"}
	for _, full := range []bool{false, true} {
		r.ShownInFull = &full
		c := askedInTelegram("Ada", r)
		if strings.Contains(c.labels(), "Allow") != full || strings.Contains(c.text(), "Open Acorn to see all of it") == full {
			t.Errorf("shown in full %v: %s, %q", full, c.labels(), c.text())
		}
	}
}

func TestCardFormats(t *testing.T) {
	c := (&card{}).write(plain, "🔐 ").write(bold, "Pip").write(plain, " wants to").write(block, "rm <b> ```*x*").
		write(plain, "\n").write(italic, "“why”").write(longQuote, "one\ntwo")
	const inTelegram = "🔐 <b>Pip</b> wants to\n<pre>rm &lt;b&gt; ```*x*</pre>\n<i>“why”</i>\n<blockquote expandable>one\ntwo</blockquote>"
	if got := c.html(); got != inTelegram {
		t.Errorf("%s\nwant\n%s", got, inTelegram)
	}
	const inSlack = `[{"elements":[{"elements":[{"text":"🔐 ","type":"text"},{"style":{"bold":true},"text":"Pip","type":"text"},{"text":" wants to","type":"text"}],"type":"rich_text_section"},` +
		`{"elements":[{"text":"rm \u003cb\u003e ` + "```" + `*x*","type":"text"}],"type":"rich_text_preformatted"},` +
		`{"elements":[{"style":{"italic":true},"text":"“why”","type":"text"}],"type":"rich_text_section"},` +
		`{"elements":[{"text":"one\ntwo","type":"text"}],"type":"rich_text_quote"}],"type":"rich_text"}]`
	if got := string(domain.MustJSON(richBlocks(c))); got != inSlack {
		t.Errorf("%s\nwant\n%s", got, inSlack)
	}
	if got := c.text(); got != "🔐 Pip wants to\nrm <b> ```*x*\n“why”\none\ntwo" {
		t.Errorf("as text: %q", got)
	}
}

func TestCardNamesItsMessenger(t *testing.T) {
	secret := domain.ApprovalRequest{Kind: approvals.KindSecretRequest, SecretRequest: &domain.SecretAsk{Name: "TOKEN"}}
	question := domain.ApprovalRequest{Kind: approvals.KindQuestion, Title: "Reply to this message in Telegram?", Options: []domain.ApprovalOption{{ID: "reply", Kind: "text"}}}
	for name, c := range map[string]struct {
		w             chatWords
		secret, reply string
	}{
		"Telegram": {(&tgConfig{}).words(), "Telegram keeps your messages.", "\nReply to this message to answer."},
		"Slack":    {(&slackConfig{}).words(), "Slack keeps your messages.", "\nReply in the thread of this message to answer."},
	} {
		if text := approvalCard("Pip", secret, time.UTC, c.w).text(); !strings.HasSuffix(text, c.secret) {
			t.Errorf("%s: %q", name, text)
		}
		if text := approvalCard("Pip", question, time.UTC, c.w).text(); !strings.HasSuffix(text, c.reply) || !strings.Contains(text, question.Title) {
			t.Errorf("%s: %q", name, text)
		}
	}
}

func TestCardOfAnEarlierVersion(t *testing.T) {
	var cards []sentCard
	if err := json.Unmarshal([]byte(`[{"channelId":"c1","chatId":-5,"messageId":12,"text":"<b>Pip</b>","question":true}]`), &cards); err != nil {
		t.Fatal(err)
	}
	if !cards[0].is("c1", tgPlace(-5, 12)) || cards[0].is("c1", tgPlace(-5, 13)) || cards[0].is("c2", tgPlace(-5, 12)) || !cards[0].Question {
		t.Fatalf("%+v", cards)
	}
}

func TestSecretCardsAlreadySentAreStillKnown(t *testing.T) {
	if got := (&tgConfig{}).words().secretCardMarker(); got != "Do not send it here: Telegram keeps your messages." {
		t.Errorf("replies to cards that were sent with the old words reach the bot: %q", got)
	}
}

func TestTheLongestCardCanStillBeClosed(t *testing.T) {
	emoji := strings.Repeat("😀", 5000)
	now := time.Now()
	r := domain.ApprovalRequest{Kind: approvals.KindQuestion, CreatedAt: now, ExpiresAt: domain.Ptr(now.Add(20 * time.Hour)),
		State: domain.ApprovalAllowed, Answer: &emoji, Attachments: make([]domain.AttachmentRef, 10), Questions: []domain.Question{{Text: "?"}}}
	free := cardLimit - units(questionCard("Pip", r, (&tgConfig{}).words()).text())
	r.Questions[0].Text += strings.Repeat("x", free)
	longest := map[string]domain.ApprovalRequest{
		"question": r,
		"command": {Kind: "execute", Summary: "run a command", Preview: &emoji, CreatedAt: now, ExpiresAt: r.ExpiresAt,
			State: domain.ApprovalDenied, RuleID: domain.Ptr("r"), Answer: &emoji},
	}
	if n := units(questionCard("Pip", r, (&tgConfig{}).words()).text()); n != cardLimit {
		t.Fatalf("the longest question has %d", n)
	}
	for name, r := range longest {
		c := askedInTelegram("Pip", r)
		c.ofTask(emoji)
		if n := units(c.closed(resultLine(r)).text()); n > tgMaxLen {
			t.Errorf("%s: %d", name, n)
		}
	}
}
