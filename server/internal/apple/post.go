package apple

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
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
		Flagged: m.Flagged, Attachments: m.Attachments, Snippet: domain.Truncate(m.Snippet, 200)}
	if full {
		r.To, r.Cc, r.Text, r.Snippet = m.To, m.Cc, m.Text, ""
		if m.Partial {
			r.Note = "Mail has not downloaded the whole message, so the text can be incomplete. The user can open it once in Mail."
			if m.Text == "" {
				r.Snippet = m.Snippet
			}
		}
		r.NextOffset = nextOffset(m.Offset, m.Length)
	}
	return r
}

func (s *Service) mailTools() []tools.Tool {
	return []tools.Tool{
		tool(s, "mail_mailboxes", "List mailboxes", "List the mailboxes of the user's Mail app with their unread counts.", reads, tools.Kept, tools.Schema(tools.Props{"device": tools.Str(deviceHelp)}), s.mailboxes),
		tool(s, "mail_search", "Search mail", "Search the user's Mail app, newest first. It looks at subject, sender, recipients and the short summary, not at the full text. Without a mailbox: all except Junk, Trash and Drafts.", reads, tools.Others,
			tools.Schema(tools.Props{"query": tools.Str("Words that must all be there."), "from": tools.Str("Sender: a part of the name or address."), "to": tools.Str("Recipient: a part of the name or address."),
				"mailbox": tools.Str("Only this mailbox, as in mail_mailboxes (INBOX, Sent Messages, ...)."), "account": tools.Str("Only this account."), "unread": tools.Flag("Only unread mail."), "flagged": tools.Flag("Only flagged mail."),
				"since": tools.Str("Only from this day or time on."), "before": tools.Str("Only before this day or time."), "limit": tools.Int("Default 20, at most 100."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}), s.mailSearch),
		tool(s, "mail_read", "Read a mail", "Read one mail: people, text and names of attachments. It stays unread in Mail.", reads, tools.Others, tools.Schema(tools.Props{"id": tools.Str("Mail id."), "offset": tools.Int(offsetHelp)}, "id"), s.mailRead),
		tool(s, "mail_send", "Send a mail", "Send a mail from the user's Mail app, in the user's name. The user sees recipients and text and must allow every mail. To answer a mail, use the sender's address and \"Re: \" with the same subject.", sends, tools.Clean,
			tools.Schema(tools.Props{"to": tools.List("Recipient addresses."), "cc": tools.List("Cc addresses."), "bcc": tools.List("Bcc addresses."), "subject": tools.Str("Subject."), "text": tools.Str("The mail, plain text."),
				"from": tools.Str("One of the user's own addresses (default: Mail's default account)."), "device": tools.Str(deviceHelp)}, "to", "subject", "text"), s.mailSend),
	}
}

func (s *Service) mailboxes(ctx context.Context, call tools.Call, a struct{ Device string }) (tools.Result, error) {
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
	return tools.Text(tools.Table(tools.Props{"device": d.Name}, "mailboxes", out.Items, "")), nil
}

func (s *Service) mailSearch(ctx context.Context, call tools.Call, a struct {
	Query, From, To, Mailbox, Account, Since, Before, Cursor, Device string
	Unread, Flagged                                                  bool
	Limit                                                            int
}) (tools.Result, error) {
	loc := s.loc(ctx)
	p := tools.Props{"query": a.Query, "from": a.From, "to": a.To, "mailbox": a.Mailbox, "account": a.Account, "unread": a.Unread, "flagged": a.Flagged, "limit": limitOr(a.Limit, 20, 100)}
	if err := sinceBefore(p, a.Since, a.Before, loc); err != nil {
		return tools.Result{}, err
	}
	var out page[wireMail]
	d, err := s.askPage(ctx, p, a.Cursor, request{call: call, kind: Mail, action: "mail_search", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]mailRow, len(out.Items))
	for i, m := range out.Items {
		rows[i] = m.row(d, loc, false)
	}
	return s.fromOthers(ctx, call, Mail, d, tools.Table(tools.Props{"timeZone": loc.String()}, "mails", rows, tagID(d, out.Next))), nil
}

func sinceBefore(p tools.Props, since, before string, loc *time.Location) error {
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
	loc := s.loc(ctx)
	var m wireMail
	d, err := s.askID(ctx, a.ID, "id", tools.Props{"offset": max(a.Offset, 0), "limit": textPage}, request{call: call, kind: Mail, action: "mail"}, &m)
	if err != nil {
		return tools.Result{}, err
	}
	return s.fromOthers(ctx, call, Mail, d, tools.Compact(m.row(d, loc, true))), nil
}

// OutgoingMail is the input of a mail_send approval and what the device gets:
// what the card shows is what is sent.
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
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, a) }) {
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
	d, err := s.create(ctx, request{call: call, kind: Mail, action: "mail_send", device: a.Device, params: m},
		card{title: "Send a mail to " + domain.Truncate(strings.Join(m.To, ", "), 120), preview: strings.Join(lines, "\n"), input: m}, nil)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(fmt.Sprintf("Handed to Mail on %s for %s. Mail sends it now; when it cannot, it stays in the Outbox.", d.Name, strings.Join(m.To, ", "))), nil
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
	r := messageRow{Date: local(m.Date, loc), From: m.From.String(), Text: domain.Truncate(m.Text, 4000), Attachments: m.Attachments}
	if m.Mine {
		r.From = "the user"
	}
	return r
}

func (s *Service) messageTools() []tools.Tool {
	return []tools.Tool{
		tool(s, "message_chats", "List chats", "List the chats of the user's Messages app (iMessage, SMS), last active first.", reads, tools.Others,
			tools.Schema(tools.Props{"query": tools.Str("Only chats with this name, number or address."), "unread": tools.Flag("Only chats with unread messages."), "limit": tools.Int("Default 20, at most 100."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}), s.messageChats),
		tool(s, "message_read", "Read a chat", "Read the messages of one chat, newest page first, in the order they were written. They stay unread on the user's devices.", reads, tools.Others,
			tools.Schema(tools.Props{"chat": tools.Str("Chat id from message_chats or message_search."), "since": tools.Str("Only from this day or time on."), "before": tools.Str("Only before this day or time."), "limit": tools.Int("Default 30, at most 200."), "cursor": tools.Str("The \"next\" value of the last result, to get older messages.")}, "chat"), s.messageRead),
		tool(s, "message_search", "Search messages", "Search the text of the user's messages, newest first.", reads, tools.Others,
			tools.Schema(tools.Props{"query": tools.Str("Words that must all be there."), "since": tools.Str("Only from this day or time on."), "before": tools.Str("Only before this day or time."), "limit": tools.Int("Default 20, at most 100."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}, "query"), s.messageSearch),
		tool(s, "message_send", "Send a message", "Send a message from the user's Messages app, in the user's name. The user sees recipient and text and must allow every message.", sends, tools.Clean,
			tools.Schema(tools.Props{"to": tools.Str("A chat id from message_chats, or a phone number with country code (+49...) or an email address. Find it first (contact_find); do not guess it."), "text": tools.Str("The message."), "device": tools.Str(deviceHelp)}, "to", "text"), s.messageSend),
	}
}

func (s *Service) messageChats(ctx context.Context, call tools.Call, a struct {
	Query, Cursor, Device string
	Unread                bool
	Limit                 int
}) (tools.Result, error) {
	loc := s.loc(ctx)
	var out page[wireChat]
	d, err := s.askPage(ctx, tools.Props{"query": a.Query, "unread": a.Unread, "limit": limitOr(a.Limit, 20, 100)}, a.Cursor,
		request{call: call, kind: Messages, action: "message_chats", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	type chatRow struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		People   []string `json:"people,omitempty"`
		Service  string   `json:"service,omitempty"`
		LastDate string   `json:"lastDate"`
		LastFrom string   `json:"lastFrom,omitempty"`
		LastText string   `json:"lastText,omitempty"`
		Unread   int      `json:"unread,omitempty"`
	}
	rows := make([]chatRow, len(out.Items))
	for i, c := range out.Items {
		row := chatRow{ID: tagID(d, c.ID), Name: c.Name, Service: c.Service, LastDate: local(c.LastDate, loc), LastText: domain.Truncate(c.LastText, 160), Unread: c.Unread}
		if c.LastMine {
			row.LastFrom = "the user"
		}
		for _, p := range c.People {
			row.People = append(row.People, p.String())
		}
		rows[i] = row
	}
	return s.fromOthers(ctx, call, Messages, d, tools.Table(tools.Props{"timeZone": loc.String()}, "chats", rows, tagID(d, out.Next))), nil
}

func (s *Service) messageRead(ctx context.Context, call tools.Call, a struct {
	Chat, Since, Before, Cursor string
	Limit                       int
}) (tools.Result, error) {
	loc := s.loc(ctx)
	p := tools.Props{"limit": limitOr(a.Limit, 30, 200)}
	if err := sinceBefore(p, a.Since, a.Before, loc); err != nil {
		return tools.Result{}, err
	}
	d, chat, err := s.owner(ctx, a.Chat, request{call: call, kind: Messages})
	if err != nil {
		return tools.Result{}, err
	}
	p["chat"] = chat
	if a.Cursor != "" {
		_, cursor, err := deviceOfID([]Device{d}, a.Cursor)
		if err != nil {
			return tools.Result{}, errorf("This cursor is of another device than the chat. Use a \"next\" value unchanged and together with the chat it came from.")
		}
		p["cursor"] = cursor
	}
	var out struct {
		page[wireMessage]
		Chat wireChat `json:"chat"`
	}
	if err := s.askDevice(ctx, d, request{call: call, kind: Messages, action: "message_read", params: p}, &out); err != nil {
		return tools.Result{}, err
	}
	rows := make([]messageRow, len(out.Items))
	for i, m := range out.Items {
		rows[i] = m.row(loc)
	}
	return s.fromOthers(ctx, call, Messages, d, tools.Table(tools.Props{"timeZone": loc.String(), "chat": out.Chat.Name}, "messages", rows, tagID(d, out.Next))), nil
}

func (s *Service) messageSearch(ctx context.Context, call tools.Call, a struct {
	Query, Since, Before, Cursor, Device string
	Limit                                int
}) (tools.Result, error) {
	if strings.TrimSpace(a.Query) == "" {
		return tools.Result{}, errorf("query is empty. To see the newest messages use message_chats and message_read.")
	}
	loc := s.loc(ctx)
	p := tools.Props{"query": a.Query, "limit": limitOr(a.Limit, 20, 100)}
	if err := sinceBefore(p, a.Since, a.Before, loc); err != nil {
		return tools.Result{}, err
	}
	var out page[wireMessage]
	d, err := s.askPage(ctx, p, a.Cursor, request{call: call, kind: Messages, action: "message_search", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]messageRow, len(out.Items))
	for i, m := range out.Items {
		r := m.row(loc)
		r.Text, r.Chat, r.ChatName = domain.Truncate(m.Text, 500), tagID(d, m.Chat), m.ChatName
		rows[i] = r
	}
	return s.fromOthers(ctx, call, Messages, d, tools.Table(tools.Props{"timeZone": loc.String()}, "messages", rows, tagID(d, out.Next))), nil
}

// OutgoingMessage is the input of a message_send approval.
type OutgoingMessage struct {
	// To is who gets it, as people read it.
	To      []string `json:"to"`
	Chat    string   `json:"chat,omitempty"`
	Service string   `json:"service,omitempty"`
	Text    string   `json:"text"`
}

// messageDraft is what a device gets to send a message: to a chat, or to an
// address without a chat.
type messageDraft struct {
	Text    string `json:"text"`
	Chat    string `json:"chat,omitempty"`
	Address string `json:"address,omitempty"`
}

var phone = regexp.MustCompile(`^\+?[0-9][0-9 ()/.-]{4,24}$`)

// messageTarget asks a device who is behind a number, an address or a chat id.
func (s *Service) messageTarget(ctx context.Context, r request, to string, out *wireChat) (Device, error) {
	number := phone.MatchString(to)
	if number && !strings.HasPrefix(to, "+") {
		return Device{}, errorf("Give the number with its country code, for example +49 170 1234567.")
	}
	if _, err := address(to); number || err == nil {
		r.params = tools.Props{"address": to}
		return s.ask(ctx, r, out)
	}
	ov, err := s.Overview(ctx)
	if err != nil {
		return Device{}, err
	}
	if _, _, err := deviceOfID(ov.Devices, to); err != nil {
		return Device{}, errorf("%q is not a chat id, a phone number or an email address. Use message_chats or contact_find first.", to)
	}
	return s.askID(ctx, to, "chat", tools.Props{}, r, out)
}

func (s *Service) messageSend(ctx context.Context, call tools.Call, a struct{ To, Text, Device string }) (tools.Result, error) {
	a.To = strings.TrimSpace(a.To)
	if strings.TrimSpace(a.Text) == "" {
		return tools.Result{}, errorf("text is empty.")
	}
	// Ask the device who that is before the user is asked: the card must name
	// the people who get it.
	r := request{call: call, kind: Messages, action: "message_target", device: a.Device}
	var c wireChat
	d, err := s.messageTarget(ctx, r, a.To, &c)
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
	if err := s.allow(ctx, call, card{title: "Send a message to " + domain.Truncate(who, 120), preview: preview + "\n\n" + a.Text, input: out}); err != nil {
		return tools.Result{}, err
	}
	p := messageDraft{Text: a.Text, Chat: c.ID}
	if c.ID == "" {
		p.Address = c.People[0].Address
	}
	if err := s.askDevice(ctx, d, request{call: call, kind: Messages, action: "message_send", params: p, write: true}, nil); err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Handed to Messages on " + d.Name + " for " + who + ". Messages shows the user if it cannot be delivered."), nil
}
