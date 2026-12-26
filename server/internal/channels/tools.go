package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

// Tools returns the tool provider for the Acorn MCP server: bots that an
// enabled email channel delivers to get email_reply and email_send.
func (s *Service) Tools() tools.Provider { return emailTools{s} }

type emailTools struct{ s *Service }

func (t emailTools) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	if _, ok := t.s.emailChannelOf(botID); !ok {
		return nil, nil
	}
	mails := domain.ToolClass{Effect: domain.Sends, Asks: domain.Always}
	return []tools.Tool{
		{
			Name: "email_reply", Class: mails, Answer: tools.Clean,
			Description: "Answer an email that was delivered to you, by email. The reply goes to the sender (with replyAll also to the other recipients), in the same conversation. The user must approve every email and may change it before it goes out. Write plain text.",
			InputSchema: tools.Schema(tools.Props{
				"mailId":   tools.Str("The mail id from the note above the email."),
				"text":     tools.Str("The body of the reply, plain text."),
				"replyAll": tools.Flag("Also send to the other To and Cc recipients."),
				"cc":       tools.List("More addresses for Cc (optional)."),
				"reason":   tools.Str("One short sentence for the user: why this email goes out."),
			}, "mailId", "text"),
			Handler: tools.Handle(error.Error, t.reply),
		},
		{
			Name: "email_send", Class: mails, Answer: tools.Clean,
			Description: "Send a new email from your mailbox. The user must approve every email and may change it before it goes out. Write plain text.",
			InputSchema: tools.Schema(tools.Props{
				"to":      tools.List("Recipient addresses."),
				"cc":      tools.List("Cc addresses (optional)."),
				"subject": tools.Str("Subject line."),
				"text":    tools.Str("The body, plain text."),
				"reason":  tools.Str("One short sentence for the user: why this email goes out."),
			}, "to", "subject", "text"),
			Handler: tools.Handle(error.Error, t.send),
		},
	}, nil
}

// emailChannelOf returns the first enabled email channel of a bot.
func (s *Service) emailChannelOf(botID string) (record, bool) {
	if !s.featureOn() {
		return record{}, false
	}
	for _, r := range s.all() {
		if r.Email != nil && r.Enabled && r.BotID == botID {
			return r, true
		}
	}
	return record{}, false
}

// addressList is a list of addresses in the arguments of a tool. Bots often
// write a single address as a string.
type addressList []string

func (l *addressList) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*l = addressList{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(l))
}

// allowedMail is a mail that may go out, as the user left it on the card.
type allowedMail struct {
	mail    approvals.Email
	changed string // tells the bot what the user changed
	asked   bool   // a person said yes, not a rule
}

// approve asks the user (an approval card) unless a rule for exactly these
// recipients allows it. Email never goes out on a preset alone. notes are what
// the card warns of. why says why nothing goes out.
func (s *Service) approve(ctx context.Context, call tools.Call, title, reason string, m approvals.Email, notes []domain.ApprovalWarning) (a allowedMail, why string) {
	turn := call.TurnID
	if turn == "" {
		turn = s.Engine.CurrentTurn(call.Session)
	}
	r := approvals.RequestFor(call, turn)
	r.Title, r.Preview, r.Input, r.Reason, r.Editable, r.Notes = title, m.Recipients(), domain.MustJSON(m), reason, "email", notes
	d := s.Approvals.Check(ctx, r)
	if !d.Allowed {
		return a, d.Refused("the email was not sent")
	}
	a = allowedMail{mail: m, asked: d.RequestID != ""}
	if len(d.Input) > 0 {
		a.mail = approvals.Email{}
		if err := json.Unmarshal(d.Input, &a.mail); err != nil {
			return a, "The changed email could not be read; it was not sent."
		}
		a.changed = "\n\nThe user changed the email before it went out. " + approvals.EditsText(d.Edits)
	}
	return a, ""
}

func (t emailTools) reply(ctx context.Context, call tools.Call, a struct {
	MailID   string      `json:"mailId"`
	Text     string      `json:"text"`
	ReplyAll bool        `json:"replyAll"`
	Cc       addressList `json:"cc"`
	Reason   string      `json:"reason"`
}) (tools.Result, error) {
	s := t.s
	if strings.TrimSpace(a.Text) == "" {
		return tools.Error("The reply is empty."), nil
	}
	it, err := s.Store.Item(ctx, strings.TrimSpace(a.MailID))
	if err != nil {
		return tools.Error("No mail with this id. Use the mail id from the note above the email."), nil
	}
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	src := d.Source
	if it.Kind != domain.KindUserMessage || src == nil || src.Kind != domain.SourceEmail {
		return tools.Error("This id is not an email."), nil
	}
	if b, err := s.Store.BotByThread(ctx, it.ThreadID); err != nil || b.ID != call.BotID {
		return tools.Error("This email was not delivered to you."), nil
	}
	r, ok := s.get(src.ChannelID)
	if !ok {
		return tools.Error("The email channel this mail came through was removed."), nil
	}
	if !r.Enabled || !s.featureOn() {
		return tools.Error("The email channel is switched off in Acorn."), nil
	}
	m := approvals.Email{Subject: replySubject(src.Subject), Text: a.Text}
	m.To, _ = approvals.CleanAddresses([]string{src.FromAddress})
	if len(m.To) == 0 {
		return tools.Error("The email has no sender address to reply to."), nil
	}
	if a.ReplyAll {
		others, _ := approvals.CleanAddresses(addressesIn(src.To, src.Cc))
		for _, o := range others {
			if !slices.Contains(m.To, o) && !slices.Contains(r.Email.OwnAddrs, o) && !matchesAddress(o, r.Email.BotAddresses) {
				m.Cc = append(m.Cc, o)
			}
		}
	}
	extra, err := approvals.CleanAddresses(a.Cc)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	for _, x := range extra {
		if !slices.Contains(m.Cc, x) && !slices.Contains(m.To, x) {
			m.Cc = append(m.Cc, x)
		}
	}
	title := "Reply by email to " + strings.Join(m.To, ", ") + ": " + m.Subject
	if r.Email.Provider == ProviderAccount {
		return s.sendFromAccount(ctx, call, r, title, a.Reason, m, src), nil
	}
	return s.sendMail(ctx, call, r.ID, title, a.Reason, m,
		func(c *zohoClient, account string, out zohoOutgoing) error {
			return c.reply(ctx, account, src.Ref, out)
		})
}

func (t emailTools) send(ctx context.Context, call tools.Call, a struct {
	To      addressList `json:"to"`
	Cc      addressList `json:"cc"`
	Subject string      `json:"subject"`
	Text    string      `json:"text"`
	Reason  string      `json:"reason"`
}) (tools.Result, error) {
	s := t.s
	r, ok := s.emailChannelOf(call.BotID)
	if !ok {
		return tools.Error("You have no email channel."), nil
	}
	to, err := approvals.CleanAddresses(a.To)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	cc, err := approvals.CleanAddresses(a.Cc)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	if len(to) == 0 {
		return tools.Error("The email needs a recipient."), nil
	}
	if strings.TrimSpace(a.Subject) == "" || strings.TrimSpace(a.Text) == "" {
		return tools.Error("The email needs a subject and a text."), nil
	}
	m := approvals.Email{To: to, Cc: cc, Subject: strings.TrimSpace(a.Subject), Text: a.Text}
	title := "Send an email to " + strings.Join(to, ", ") + ": " + m.Subject
	if r.Email.Provider == ProviderAccount {
		return s.sendFromAccount(ctx, call, r, title, a.Reason, m, nil), nil
	}
	return s.sendMail(ctx, call, r.ID, title, a.Reason, m,
		func(c *zohoClient, account string, out zohoOutgoing) error { return c.send(ctx, account, out) })
}

const changedMeanwhile = "The email channel was changed or removed meanwhile, so the email was not sent."

// sendMail asks the user, sends through Zoho the mail that they allowed and
// tells the bot how it went.
func (s *Service) sendMail(ctx context.Context, call tools.Call, channelID, title, reason string, m approvals.Email,
	send func(c *zohoClient, account string, out zohoOutgoing) error) (tools.Result, error) {
	cannot := func(err error) (tools.Result, error) {
		if again := signInProblem(err); again != "" {
			s.setStatus(channelID, StateNeedsSignIn, again)
		}
		return tools.Error("The email channel cannot send: " + err.Error()), nil
	}
	r, _, err := s.openMailbox(ctx, channelID) // the card names the sender
	if err != nil {
		return cannot(err)
	}
	m.From = r.Email.FromAddress
	a, why := s.approve(ctx, call, title, reason, m, nil)
	if why != "" {
		return tools.Text(why), nil
	}
	// The user may have taken an hour, and changed the channel meanwhile.
	r, c, err := s.openMailbox(ctx, channelID)
	if err != nil {
		return cannot(err)
	}
	if !r.Enabled || r.Email.FromAddress != m.From {
		return tools.Error(changedMeanwhile), nil
	}
	m = a.mail
	if err := send(c, r.Email.AccountID, zohoOutgoing{FromAddress: m.From, ToAddress: strings.Join(m.To, ","),
		CcAddress: strings.Join(m.Cc, ","), Subject: m.Subject, Content: m.Text, MailFormat: "plaintext"}); err != nil {
		return cannot(err)
	}
	what := "Email"
	if call.Tool.Name == "email_reply" {
		what = "Reply"
	}
	return tools.Text(fmt.Sprintf("%s sent from %s to %s.", what, m.From, m.Recipients()) + a.changed), nil
}

func replySubject(s string) string {
	s = strings.TrimSpace(s)
	l := strings.ToLower(s)
	if strings.HasPrefix(l, "re:") || strings.HasPrefix(l, "aw:") {
		return s
	}
	return "Re: " + s
}
