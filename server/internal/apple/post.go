package apple

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"acorn/internal/tools"
)

type person struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

type wireMail struct {
	ID          string    `json:"id"`
	Subject     string    `json:"subject"`
	From        person    `json:"from"`
	To          []person  `json:"to"`
	Cc          []person  `json:"cc"`
	Date        time.Time `json:"date"`
	Mailbox     string    `json:"mailbox"`
	Account     string    `json:"account"`
	Unread      bool      `json:"unread"`
	Flagged     bool      `json:"flagged"`
	Snippet     string    `json:"snippet"`
	Attachments []string  `json:"attachments"`
	Text        string    `json:"text"`
	Offset      int       `json:"offset"`
	Length      int       `json:"length"`
	Partial     bool      `json:"partial"`
}

type mailRow struct {
	ID          string   `json:"id"`
	Date        string   `json:"date"`
	From        person   `json:"from"`
	To          []person `json:"to,omitempty"`
	Cc          []person `json:"cc,omitempty"`
	Subject     string   `json:"subject"`
	Mailbox     string   `json:"mailbox,omitempty"`
	Account     string   `json:"account,omitempty"`
	Unread      bool     `json:"unread,omitempty"`
	Flagged     bool     `json:"flagged,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	Snippet     string   `json:"snippet,omitempty"`
	Note        string   `json:"note,omitempty"`
	Text        string   `json:"text,omitempty"`
	NextOffset  int      `json:"nextOffset,omitempty"`
}

func (m wireMail) row(d Device, loc *time.Location, full bool) mailRow {
	r := mailRow{ID: tagID(d, m.ID), Date: local(m.Date, loc), From: m.From, Subject: m.Subject, Mailbox: m.Mailbox, Account: m.Account, Unread: m.Unread,
		Flagged: m.Flagged, Attachments: m.Attachments, Snippet: clip(m.Snippet, 200)}
	if full {
		r.To, r.Cc, r.Text, r.Snippet = m.To, m.Cc, m.Text, ""
		if m.Partial {
			r.Note = "Mail has not downloaded the whole message, so the text can be incomplete. The user can open it once in Mail."
			if m.Text == "" {
				r.Snippet = m.Snippet
			}
		}
		if end := m.Offset + len([]rune(m.Text)); m.Text != "" && end < m.Length {
			r.NextOffset = end
		}
	}
	return r
}

func (s *Service) mailTools() []tools.Tool {
	return []tools.Tool{
		tool("mail_mailboxes", "List mailboxes", "List the mailboxes of the user's Mail app with their unread counts.", reads, schema(props{"device": str(deviceHelp)}), s.mailboxes),
		tool("mail_search", "Search mail", "Search the user's Mail app, newest first. It looks at subject, sender, recipients and the short summary, not at the full text. Without a mailbox: all except Junk, Trash and Drafts.", reads,
			schema(props{"query": str("Words that must all be there."), "from": str("Sender: a part of the name or address."), "to": str("Recipient: a part of the name or address."),
				"mailbox": str("Only this mailbox, as in mail_mailboxes (INBOX, Sent Messages, ...)."), "account": str("Only this account."), "unread": flag("Only unread mail."), "flagged": flag("Only flagged mail."),
				"since": str("Only from this day or time on."), "before": str("Only before this day or time."), "limit": num("Default 20, at most 100."), "cursor": str(cursorHelp), "device": str(deviceHelp)}), s.mailSearch),
		tool("mail_read", "Read a mail", "Read one mail: people, text and names of attachments. It stays unread in Mail.", reads, schema(props{"id": str("Mail id."), "offset": num(offsetHelp)}, "id"), s.mailRead),
		tool("mail_send", "Send a mail", "Send a mail from the user's Mail app, in the user's name. The user sees recipients and text and must allow every mail. To answer a mail, use the sender's address and \"Re: \" with the same subject.", sends,
			schema(props{"to": list("Recipient addresses."), "cc": list("Cc addresses."), "bcc": list("Bcc addresses."), "subject": str("Subject."), "text": str("The mail, plain text."),
				"from": str("One of the user's own addresses (default: Mail's default account)."), "device": str(deviceHelp)}, "to", "subject", "text"), s.mailSend),
	}
}

func (s *Service) mailboxes(ctx context.Context, call tools.Call, a struct{ Device string }) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "mail_mailboxes", "List mailboxes"); err != nil {
		return tools.Result{}, err
	}
	var out struct {
		Items []struct {
			Name    string `json:"name"`
			Account string `json:"account,omitempty"`
			Total   int    `json:"total"`
			Unread  int    `json:"unread"`
		} `json:"items"`
	}
	d, err := s.ask(ctx, request{call: call, kind: Mail, action: "mail_mailboxes", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(table(props{"device": d.Name}, "mailboxes", anys(out.Items), "")), nil
}

func (s *Service) mailSearch(ctx context.Context, call tools.Call, a struct {
	Query, From, To, Mailbox, Account, Since, Before, Cursor, Device string
	Unread, Flagged                                                  bool
	Limit                                                            int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "mail_search", "Search mail"); err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	p := props{"query": a.Query, "from": a.From, "to": a.To, "mailbox": a.Mailbox, "account": a.Account, "unread": a.Unread, "flagged": a.Flagged, "limit": limitOr(a.Limit, 20, 100)}
	if err := sinceBefore(p, a.Since, a.Before, loc); err != nil {
		return tools.Result{}, err
	}
	var out struct {
		Items []wireMail `json:"items"`
		Next  string     `json:"next"`
	}
	d, err := s.askPage(ctx, request{call: call, kind: Mail, action: "mail_search", params: p, device: a.Device}, a.Cursor, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]any, len(out.Items))
	for i, m := range out.Items {
		rows[i] = m.row(d, loc, false)
	}
	return s.fromOthers(ctx, call, Mail, d, table(props{"timeZone": loc.String()}, "mails", rows, nextCursor(d, out.Next))), nil
}

func sinceBefore(p props, since, before string, loc *time.Location) error {
	for key, v := range map[string]string{"since": since, "before": before} {
		if v == "" {
			continue
		}
		m, err := parseMoment(key, v, loc)
		if err != nil {
			return err
		}
		p[key] = m.at.UTC().Format(time.RFC3339)
	}
	return nil
}

func (s *Service) mailRead(ctx context.Context, call tools.Call, a struct {
	ID     string
	Offset int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "mail_read", "Read a mail"); err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	var m wireMail
	d, err := s.askID(ctx, a.ID, "id", request{call: call, kind: Mail, action: "mail", params: props{"offset": max(a.Offset, 0), "limit": textPage}}, &m)
	if err != nil {
		return tools.Result{}, err
	}
	return s.fromOthers(ctx, call, Mail, d, compact(m.row(d, loc, true))), nil
}

// OutgoingMail is the input of a mail_send approval: what the card shows is
// what is sent.
type OutgoingMail struct {
	From    string   `json:"from,omitempty"`
	To      []string `json:"to"`
	Cc      []string `json:"cc,omitempty"`
	Bcc     []string `json:"bcc,omitempty"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
}

func addresses(in []string) ([]string, error) {
	out := []string{}
	for _, v := range in {
		a, err := address(v)
		if err != nil {
			return nil, err
		}
		dup := false
		for _, o := range out {
			dup = dup || strings.EqualFold(o, a)
		}
		if !dup {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Service) mailSend(ctx context.Context, call tools.Call, a struct {
	OutgoingMail
	Device string `json:"device"`
}) (tools.Result, error) {
	m := a.OutgoingMail
	var err error
	if m.To, err = addresses(m.To); err != nil {
		return tools.Result{}, err
	}
	if m.Cc, err = addresses(m.Cc); err != nil {
		return tools.Result{}, err
	}
	if m.Bcc, err = addresses(m.Bcc); err != nil {
		return tools.Result{}, err
	}
	if m.From != "" {
		if m.From, err = address(m.From); err != nil {
			return tools.Result{}, err
		}
	}
	if len(m.To) == 0 {
		return tools.Result{}, errorf("to is empty: a mail needs a recipient.")
	}
	m.Subject = strings.Join(strings.Fields(m.Subject), " ")
	if m.Subject == "" || strings.TrimSpace(m.Text) == "" {
		return tools.Result{}, errorf("A mail needs a subject and a text.")
	}
	r := request{call: call, kind: Mail, action: "mail_send", device: a.Device, write: true,
		params: props{"from": m.From, "to": m.To, "cc": orEmpty(m.Cc), "bcc": orEmpty(m.Bcc), "subject": m.Subject, "text": m.Text}}
	if r.device, err = s.reachable(ctx, r); err != nil {
		return tools.Result{}, err
	}
	var lines []string
	for _, x := range []struct {
		label string
		v     []string
	}{{"To", m.To}, {"Cc", m.Cc}, {"Bcc", m.Bcc}} {
		if len(x.v) > 0 {
			lines = append(lines, x.label+": "+strings.Join(x.v, ", "))
		}
	}
	if m.From != "" {
		lines = append(lines, "From: "+m.From)
	}
	lines = append(lines, "Subject: "+m.Subject, "", m.Text)
	if err := s.allow(ctx, call, card{tool: "mail_send", title: "Send a mail to " + clip(strings.Join(m.To, ", "), 120), preview: strings.Join(lines, "\n"), input: m, effect: sends}); err != nil {
		return tools.Result{}, err
	}
	d, err := s.ask(ctx, r, nil)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(fmt.Sprintf("Handed to Mail on %s for %s. Mail sends it now; when it cannot, it stays in the Outbox.", d.Name, strings.Join(m.To, ", "))), nil
}

func orEmpty(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// --- messages ---

type wireChat struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	People   []person  `json:"people"`
	Group    bool      `json:"group"`
	Service  string    `json:"service"`
	LastDate time.Time `json:"lastDate"`
	LastText string    `json:"lastText"`
	LastMine bool      `json:"lastFromUser"`
	Unread   int       `json:"unread"`
}

type wireMessage struct {
	ID          string    `json:"id"`
	Chat        string    `json:"chat"`
	ChatName    string    `json:"chatName"`
	From        person    `json:"from"`
	Mine        bool      `json:"fromUser"`
	Date        time.Time `json:"date"`
	Text        string    `json:"text"`
	Attachments []string  `json:"attachments"`
}

type messageRow struct {
	Date        string   `json:"date"`
	From        string   `json:"from"`
	Text        string   `json:"text,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	Chat        string   `json:"chat,omitempty"`
	ChatName    string   `json:"chatName,omitempty"`
}

func (p person) String() string {
	if p.Name != "" && p.Name != p.Address {
		return p.Name + " (" + p.Address + ")"
	}
	return p.Address
}

func (m wireMessage) row(loc *time.Location) messageRow {
	r := messageRow{Date: local(m.Date, loc), From: m.From.String(), Text: clip(m.Text, 4000), Attachments: m.Attachments}
	if m.Mine {
		r.From = "the user"
	}
	return r
}

func (s *Service) messageTools() []tools.Tool {
	return []tools.Tool{
		tool("message_chats", "List chats", "List the chats of the user's Messages app (iMessage, SMS), last active first.", reads,
			schema(props{"query": str("Only chats with this name, number or address."), "unread": flag("Only chats with unread messages."), "limit": num("Default 20, at most 100."), "cursor": str(cursorHelp), "device": str(deviceHelp)}), s.messageChats),
		tool("message_read", "Read a chat", "Read the messages of one chat, newest page first, in the order they were written. They stay unread on the user's devices.", reads,
			schema(props{"chat": str("Chat id from message_chats or message_search."), "since": str("Only from this day or time on."), "before": str("Only before this day or time."), "limit": num("Default 30, at most 200."), "cursor": str("The \"next\" value of the last result, to get older messages.")}, "chat"), s.messageRead),
		tool("message_search", "Search messages", "Search the text of the user's messages, newest first.", reads,
			schema(props{"query": str("Words that must all be there."), "since": str("Only from this day or time on."), "before": str("Only before this day or time."), "limit": num("Default 20, at most 100."), "cursor": str(cursorHelp), "device": str(deviceHelp)}, "query"), s.messageSearch),
		tool("message_send", "Send a message", "Send a message from the user's Messages app, in the user's name. The user sees recipient and text and must allow every message.", sends,
			schema(props{"to": str("A chat id from message_chats, or a phone number with country code (+49...) or an email address. Find it first (contact_find); do not guess it."), "text": str("The message."), "device": str(deviceHelp)}, "to", "text"), s.messageSend),
	}
}

func (s *Service) messageChats(ctx context.Context, call tools.Call, a struct {
	Query, Cursor, Device string
	Unread                bool
	Limit                 int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "message_chats", "List chats"); err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	var out struct {
		Items []wireChat `json:"items"`
		Next  string     `json:"next"`
	}
	d, err := s.askPage(ctx, request{call: call, kind: Messages, action: "message_chats", device: a.Device,
		params: props{"query": a.Query, "unread": a.Unread, "limit": limitOr(a.Limit, 20, 100)}}, a.Cursor, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]any, len(out.Items))
	for i, c := range out.Items {
		row := struct {
			ID       string   `json:"id"`
			Name     string   `json:"name"`
			People   []string `json:"people,omitempty"`
			Service  string   `json:"service,omitempty"`
			LastDate string   `json:"lastDate"`
			LastFrom string   `json:"lastFrom,omitempty"`
			LastText string   `json:"lastText,omitempty"`
			Unread   int      `json:"unread,omitempty"`
		}{ID: tagID(d, c.ID), Name: c.Name, Service: c.Service, LastDate: local(c.LastDate, loc), LastText: clip(c.LastText, 160), Unread: c.Unread}
		if c.LastMine {
			row.LastFrom = "the user"
		}
		for _, p := range c.People {
			row.People = append(row.People, p.String())
		}
		rows[i] = row
	}
	return s.fromOthers(ctx, call, Messages, d, table(props{"timeZone": loc.String()}, "chats", rows, nextCursor(d, out.Next))), nil
}

func (s *Service) messageRead(ctx context.Context, call tools.Call, a struct {
	Chat, Since, Before, Cursor string
	Limit                       int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "message_read", "Read a chat"); err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	p := props{"limit": limitOr(a.Limit, 30, 200)}
	if err := sinceBefore(p, a.Since, a.Before, loc); err != nil {
		return tools.Result{}, err
	}
	if a.Cursor != "" {
		ov, err := s.Overview(ctx)
		if err != nil {
			return tools.Result{}, err
		}
		if _, raw, err := deviceOfID(ov.Devices, a.Cursor); err != nil {
			return tools.Result{}, err
		} else {
			p["cursor"] = raw
		}
	}
	var out struct {
		Chat  wireChat      `json:"chat"`
		Items []wireMessage `json:"items"`
		Next  string        `json:"next"`
	}
	d, err := s.askID(ctx, a.Chat, "chat", request{call: call, kind: Messages, action: "message_read", params: p}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]any, len(out.Items))
	for i, m := range out.Items {
		rows[i] = m.row(loc)
	}
	return s.fromOthers(ctx, call, Messages, d, table(props{"timeZone": loc.String(), "chat": out.Chat.Name}, "messages", rows, nextCursor(d, out.Next))), nil
}

func (s *Service) messageSearch(ctx context.Context, call tools.Call, a struct {
	Query, Since, Before, Cursor, Device string
	Limit                                int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "message_search", "Search messages"); err != nil {
		return tools.Result{}, err
	}
	if strings.TrimSpace(a.Query) == "" {
		return tools.Result{}, errorf("query is empty. To see the newest messages use message_chats and message_read.")
	}
	loc := s.loc(ctx)
	p := props{"query": a.Query, "limit": limitOr(a.Limit, 20, 100)}
	if err := sinceBefore(p, a.Since, a.Before, loc); err != nil {
		return tools.Result{}, err
	}
	var out struct {
		Items []wireMessage `json:"items"`
		Next  string        `json:"next"`
	}
	d, err := s.askPage(ctx, request{call: call, kind: Messages, action: "message_search", params: p, device: a.Device}, a.Cursor, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]any, len(out.Items))
	for i, m := range out.Items {
		r := m.row(loc)
		r.Text, r.Chat, r.ChatName = clip(m.Text, 500), tagID(d, m.Chat), m.ChatName
		rows[i] = r
	}
	return s.fromOthers(ctx, call, Messages, d, table(props{"timeZone": loc.String()}, "messages", rows, nextCursor(d, out.Next))), nil
}

// OutgoingMessage is the input of a message_send approval.
type OutgoingMessage struct {
	// To is who gets it, as people read it.
	To      []string `json:"to"`
	Chat    string   `json:"chat,omitempty"`
	Service string   `json:"service,omitempty"`
	Text    string   `json:"text"`
}

var phone = regexp.MustCompile(`^\+?[0-9][0-9 ()/.-]{4,24}$`)

func (s *Service) messageSend(ctx context.Context, call tools.Call, a struct{ To, Text, Device string }) (tools.Result, error) {
	a.To = strings.TrimSpace(a.To)
	if strings.TrimSpace(a.Text) == "" {
		return tools.Result{}, errorf("text is empty.")
	}
	ov, err := s.Overview(ctx)
	if err != nil {
		return tools.Result{}, err
	}
	// Ask the device who that is before the user is asked: the card must name
	// the people who get it.
	var c wireChat
	r := request{call: call, kind: Messages, action: "message_target", device: a.Device}
	var d Device
	switch _, mailErr := address(a.To); {
	case phone.MatchString(a.To), mailErr == nil:
		if phone.MatchString(a.To) && !strings.HasPrefix(a.To, "+") {
			return tools.Result{}, errorf("Give the number with its country code, for example +49 170 1234567.")
		}
		r.params = props{"address": a.To}
		d, err = s.ask(ctx, r, &c)
	default:
		if _, _, err := deviceOfID(ov.Devices, a.To); err != nil {
			return tools.Result{}, errorf("%q is not a chat id, a phone number or an email address. Use message_chats or contact_find first.", a.To)
		}
		d, err = s.askID(ctx, a.To, "chat", r, &c)
	}
	if err != nil {
		return tools.Result{}, err
	}
	out := OutgoingMessage{Service: c.Service, Text: a.Text}
	for _, p := range c.People {
		out.To = append(out.To, p.String())
	}
	if len(out.To) == 0 {
		return tools.Result{}, errorf("It is not clear who is in this chat, so nothing was sent. Use a phone number or an email address.")
	}
	who := out.To[0]
	if c.Group {
		out.Chat = c.Name
		who = fmt.Sprintf("the group %s (%d people)", c.Name, len(out.To))
	}
	preview := "To: " + strings.Join(out.To, ", ")
	if out.Chat != "" {
		preview += "\nGroup: " + out.Chat
	}
	if err := s.allow(ctx, call, card{tool: "message_send", title: "Send a message to " + clip(who, 120), preview: preview + "\n\n" + a.Text, input: out, effect: sends}); err != nil {
		return tools.Result{}, err
	}
	p := props{"text": a.Text}
	if c.ID != "" {
		p["chat"] = c.ID
	} else {
		p["address"] = c.People[0].Address
	}
	if err := s.askDevice(ctx, d, request{call: call, kind: Messages, action: "message_send", params: p, write: true}, nil); err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Handed to Messages on " + d.Name + " for " + who + ". Messages shows the user if it cannot be delivered."), nil
}
