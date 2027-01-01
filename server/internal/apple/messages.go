package apple

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type person struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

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
	return tools.Merge([]tools.Tool{
		tool(s, "message_chats", "List chats", "List the chats of the user's Messages app (iMessage, SMS), last active first.", reads, tools.Others,
			tools.Schema(tools.Props{"query": tools.Str("Only chats with this name, number or address."), "unread": tools.Flag("Only chats with unread messages."), "limit": tools.Int("Default 20, at most 100."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}), s.messageChats),
		tool(s, "message_read", "Read a chat", "Read the user's Messages app (iMessage, SMS). With chat: the messages of that chat, newest page first, in the order they were written. With query: search the text of all messages, newest first. With neither: list the chats, last active first, with their ids. Messages stay unread on the user's devices.", reads, tools.Others,
			tools.Schema(tools.Props{"chat": tools.Str("Chat id from the list or a search."), "since": tools.Str("Only from this day or time on."), "before": tools.Str("Only before this day or time."), "limit": tools.Int("Default 30, at most 200."), "cursor": tools.Str("The \"next\" value of the last result, to get older messages.")}, "chat"), s.messageRead),
		tool(s, "message_search", "Search messages", "Search the text of the user's messages, newest first.", reads, tools.Others,
			tools.Schema(tools.Props{"query": tools.Str("Words that must all be there."), "since": tools.Str("Only from this day or time on."), "before": tools.Str("Only before this day or time."), "limit": tools.Int("Default 20, at most 100."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}, "query"), s.messageSearch),
		tool(s, "message_send", "Send a message", "Send a message from the user's Messages app, in the user's name. The user sees recipient and text and must allow every message.", sends, tools.Clean,
			tools.Schema(tools.Props{"to": tools.Str("A chat id from message_read, or a phone number with country code (+49...) or an email address. Find it first (contact_find); do not guess it."), "text": tools.Str("The message."), "device": tools.Str(deviceHelp)}, "to", "text"), s.messageSend),
	}, tools.Tool{Name: "message_read"}, tools.Props{
		"query":  tools.Str("Search for these words; all must be there. Not together with chat."),
		"who":    tools.Str("For the list: only chats with this name, number or address."),
		"unread": tools.Flag("For the list: only chats with unread messages."),
		"since":  tools.Str("With chat or query: only from this day or time on."),
		"before": tools.Str("With chat or query: only before this day or time."),
		"limit":  tools.Int("Default 20, or 30 for a chat; at most 100, or 200 for a chat."),
		"cursor": tools.Str(cursorHelp),
	})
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
		return tools.Result{}, errorf("query is empty. To see the newest messages use message_read.")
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

type OutgoingMessage struct {
	To      []string `json:"to"`
	Chat    string   `json:"chat,omitempty"`
	Service string   `json:"service,omitempty"`
	Text    string   `json:"text"`
}

type messageDraft struct {
	Text    string `json:"text"`
	Chat    string `json:"chat,omitempty"`
	Address string `json:"address,omitempty"`
}

var phone = regexp.MustCompile(`^\+?[0-9][0-9 ()/.-]{4,24}$`)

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
		return Device{}, errorf("%q is not a chat id, a phone number or an email address. Use message_read or contact_find first.", to)
	}
	return s.askID(ctx, to, "chat", tools.Props{}, r, out)
}

func (s *Service) messageSend(ctx context.Context, call tools.Call, a struct{ To, Text, Device string }) (tools.Result, error) {
	a.To = strings.TrimSpace(a.To)
	if strings.TrimSpace(a.Text) == "" {
		return tools.Result{}, errorf("text is empty.")
	}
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
