package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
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
	no, yes := false, true
	ann := tools.Annotations{ReadOnlyHint: &no, DestructiveHint: &no, OpenWorldHint: &yes}
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	list := func(d string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": d}
	}
	schema := func(props map[string]any, req ...string) json.RawMessage {
		return domain.MustJSON(map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false})
	}
	return []tools.Tool{
		{
			Name: "email_reply", Kind: "acorn", Annotations: ann,
			Description: "Answer an email that was delivered to you, by email. The reply goes to the sender (with replyAll also to the other recipients), in the same conversation. The user must approve every email and may change it before it goes out. Write plain text.",
			InputSchema: schema(map[string]any{
				"mailId":   str("The mail id from the note above the email."),
				"text":     str("The body of the reply, plain text."),
				"replyAll": map[string]any{"type": "boolean", "description": "Also send to the other To and Cc recipients."},
				"cc":       list("More addresses for Cc (optional)."),
				"reason":   str("One short sentence for the user: why this email goes out."),
			}, "mailId", "text"),
			Handler: t.reply,
		},
		{
			Name: "email_send", Kind: "acorn", Annotations: ann,
			Description: "Send a new email from your mailbox. The user must approve every email and may change it before it goes out. Write plain text.",
			InputSchema: schema(map[string]any{
				"to":      list("Recipient addresses."),
				"cc":      list("Cc addresses (optional)."),
				"subject": str("Subject line."),
				"text":    str("The body, plain text."),
				"reason":  str("One short sentence for the user: why this email goes out."),
			}, "to", "subject", "text"),
			Handler: t.send,
		},
	}, nil
}

// emailChannelOf returns the first enabled email channel of a bot.
func (s *Service) emailChannelOf(botID string) (record, bool) {
	if !s.featureOn() {
		return record{}, false
	}
	for _, r := range s.all() {
		if r.Kind == KindEmail && r.Enabled && r.Email != nil && r.BotID == botID {
			return r, true
		}
	}
	return record{}, false
}

type outMail = approvals.Email

func cleanAddrs(in []string) ([]string, error) { return approvals.CleanAddresses(in) }

func recipients(m outMail) string { return m.Recipients() }

// approve asks the user (an approval card) unless a rule for exactly these
// recipients allows it. Email never goes out on a preset alone. It returns
// the mail as it may go out: the user can change it on the card. changed
// tells the bot what they changed; why says why nothing goes out.
func (s *Service) approve(ctx context.Context, call tools.Call, tool, title, reason string, m outMail) (out outMail, changed, why string) {
	turn := call.TurnID
	if turn == "" {
		key := engine.CallKey(call.BotID, call.GroupID, call.TaskID)
		if key == call.BotID {
			key = call.Session()
		}
		turn = s.Engine.CurrentTurn(key)
	}
	d := s.Approvals.Check(ctx, approvals.Request{BotID: call.BotID, TurnID: turn, Kind: "acorn", Server: "acorn", Tool: tool,
		Title: title, Preview: recipients(m), Input: domain.MustJSON(m), Reason: reason, Editable: "email"})
	if d.Allowed {
		if len(d.Input) == 0 {
			return m, "", ""
		}
		// The sender stays what the channel says, whatever the card sent.
		from := m.From
		if err := json.Unmarshal(d.Input, &out); err != nil || len(out.To) == 0 {
			return m, "", "The changed email could not be read; it was not sent."
		}
		out.From = from
		return out, "\n\nThe user changed the email before it went out. " + approvals.EditsText(d.Edits), ""
	}
	why = "The user did not allow this email; it was not sent."
	switch d.Outcome {
	case approvals.OutcomeExpired:
		why = "Nobody answered the approval request in time, so the email was not sent."
	case approvals.OutcomeRule:
		why = "An approval rule blocks this email; it was not sent."
	}
	if d.Answer != "" {
		why += " Note from the user: " + d.Answer
	}
	return m, "", why
}

func (t emailTools) reply(ctx context.Context, call tools.Call) (tools.Result, error) {
	s := t.s
	var a struct {
		MailID   string   `json:"mailId"`
		Text     string   `json:"text"`
		ReplyAll bool     `json:"replyAll"`
		Cc       []string `json:"cc"`
		Reason   string   `json:"reason"`
	}
	if err := json.Unmarshal(call.Args, &a); err != nil {
		return tools.Error("The arguments are not valid: " + err.Error()), nil
	}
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
	if !ok || r.Email == nil {
		return tools.Error("The email channel this mail came through was removed."), nil
	}
	if !r.Enabled || !s.featureOn() {
		return tools.Error("The email channel is switched off in Acorn."), nil
	}
	m := outMail{From: r.Email.FromAddress, Subject: replySubject(src.Subject), Text: a.Text}
	m.To, _ = cleanAddrs([]string{src.FromAddress})
	if len(m.To) == 0 {
		return tools.Error("The email has no sender address to reply to."), nil
	}
	if a.ReplyAll {
		others, _ := cleanAddrs(addressesIn(src.To, src.Cc))
		for _, o := range others {
			if !contains(m.To, o) && !contains(r.Email.OwnAddrs, o) && !matchesAddress(o, r.Email.BotAddresses) {
				m.Cc = append(m.Cc, o)
			}
		}
	}
	extra, err := cleanAddrs(a.Cc)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	for _, x := range extra {
		if !contains(m.Cc, x) && !contains(m.To, x) {
			m.Cc = append(m.Cc, x)
		}
	}
	m, changed, why := s.approve(ctx, call, "email_reply", "Reply by email to "+strings.Join(m.To, ", ")+": "+m.Subject, a.Reason, m)
	if why != "" {
		return tools.Text(why), nil
	}
	c, err := s.zohoClientFor(ctx, r)
	if err != nil {
		return tools.Error("The email channel cannot send: " + err.Error()), nil
	}
	if r.Email.AccountID == "" {
		if r, err = s.setupZoho(ctx, r.ID, c); err != nil {
			return tools.Error("The email channel cannot send: " + err.Error()), nil
		}
	}
	if err := c.reply(ctx, r.Email.AccountID, src.Ref, zohoOutgoing{FromAddress: r.Email.FromAddress, ToAddress: strings.Join(m.To, ","),
		CcAddress: strings.Join(m.Cc, ","), Subject: m.Subject, Content: m.Text, MailFormat: "plaintext"}); err != nil {
		if errors.Is(err, errZohoSignIn) {
			s.setStatus(r.ID, StateNeedsSignIn, "Sign in again: Zoho no longer accepts the stored sign-in.")
		}
		return tools.Error("Zoho did not send the reply: " + err.Error()), nil
	}
	return tools.Text(fmt.Sprintf("Reply sent from %s to %s.", r.Email.FromAddress, recipients(m)) + changed), nil
}

func (t emailTools) send(ctx context.Context, call tools.Call) (tools.Result, error) {
	s := t.s
	var a struct {
		To      []string `json:"to"`
		Cc      []string `json:"cc"`
		Subject string   `json:"subject"`
		Text    string   `json:"text"`
		Reason  string   `json:"reason"`
	}
	if err := json.Unmarshal(call.Args, &a); err != nil {
		// A single address as a string is common; accept it.
		var b struct {
			To      string   `json:"to"`
			Cc      []string `json:"cc"`
			Subject string   `json:"subject"`
			Text    string   `json:"text"`
			Reason  string   `json:"reason"`
		}
		if json.Unmarshal(call.Args, &b) != nil {
			return tools.Error("The arguments are not valid: " + err.Error()), nil
		}
		a.To, a.Cc, a.Subject, a.Text, a.Reason = []string{b.To}, b.Cc, b.Subject, b.Text, b.Reason
	}
	r, ok := s.emailChannelOf(call.BotID)
	if !ok {
		return tools.Error("You have no email channel."), nil
	}
	to, err := cleanAddrs(a.To)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	cc, err := cleanAddrs(a.Cc)
	if err != nil {
		return tools.Error(err.Error()), nil
	}
	if len(to) == 0 {
		return tools.Error("The email needs a recipient."), nil
	}
	if strings.TrimSpace(a.Subject) == "" || strings.TrimSpace(a.Text) == "" {
		return tools.Error("The email needs a subject and a text."), nil
	}
	m := outMail{From: r.Email.FromAddress, To: to, Cc: cc, Subject: strings.TrimSpace(a.Subject), Text: a.Text}
	m, changed, why := s.approve(ctx, call, "email_send", "Send an email to "+strings.Join(to, ", ")+": "+m.Subject, a.Reason, m)
	if why != "" {
		return tools.Text(why), nil
	}
	c, err := s.zohoClientFor(ctx, r)
	if err != nil {
		return tools.Error("The email channel cannot send: " + err.Error()), nil
	}
	if r.Email.AccountID == "" || r.Email.FromAddress == "" {
		if r, err = s.setupZoho(ctx, r.ID, c); err != nil {
			return tools.Error("The email channel cannot send: " + err.Error()), nil
		}
	}
	if err := c.send(ctx, r.Email.AccountID, zohoOutgoing{FromAddress: r.Email.FromAddress, ToAddress: strings.Join(m.To, ","),
		CcAddress: strings.Join(m.Cc, ","), Subject: m.Subject, Content: m.Text, MailFormat: "plaintext"}); err != nil {
		if errors.Is(err, errZohoSignIn) {
			s.setStatus(r.ID, StateNeedsSignIn, "Sign in again: Zoho no longer accepts the stored sign-in.")
		}
		return tools.Error("Zoho did not send the email: " + err.Error()), nil
	}
	return tools.Text(fmt.Sprintf("Email sent from %s to %s.", r.Email.FromAddress, recipients(m)) + changed), nil
}

func replySubject(s string) string {
	s = strings.TrimSpace(s)
	l := strings.ToLower(s)
	if strings.HasPrefix(l, "re:") || strings.HasPrefix(l, "aw:") {
		return s
	}
	return "Re: " + s
}
