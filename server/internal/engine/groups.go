package engine

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"acorn/internal/domain"
)

const (
	reasonMention    = "mention"
	reasonEveryone   = "everyone"
	reasonReply      = "reply"
	reasonLead       = "lead"
	reasonHandoff    = "handoff"
	reasonBotMention = "bot_mention"
)

func (e *Engine) StopGroup(ctx context.Context, groupID string) {
	e.mu.Lock()
	r := e.groups[groupID]
	delete(e.groups, groupID)
	var stop []*actor
	for k, a := range e.actors {
		if a.GroupID() == groupID {
			stop = append(stop, a)
			delete(e.actors, k)
		}
	}
	e.mu.Unlock()
	if r != nil {
		r.stop()
	}
	for _, a := range stop {
		a.stop()
	}
	_ = e.Store.DeleteGroupSessions(ctx, groupID)
	e.dropState(ctx, roundPrefix+groupID)
}

func (e *Engine) StopSession(s domain.Session) {
	e.mu.Lock()
	a := e.actors[s]
	delete(e.actors, s)
	e.mu.Unlock()
	if a != nil {
		a.stop()
	}
}

func (e *Engine) SendGroupMessage(ctx context.Context, groupID string, m MessageInput) (domain.Item, error) {
	g, err := e.Store.Group(ctx, groupID)
	if err != nil {
		return domain.Item{}, err
	}
	it, msg, repeat, err := e.newMessage(ctx, g.ThreadID, m)
	if err != nil || repeat {
		return it, err
	}
	_ = e.Store.MarkRead(ctx, g.ThreadID, it.Seq)
	e.groupRunnerFor(g.ID).enqueue(&groupMsg{message: msg})
	return it, nil
}

func (e *Engine) CancelGroup(ctx context.Context, groupID string) bool {
	e.mu.Lock()
	r := e.groups[groupID]
	e.mu.Unlock()
	if r == nil {
		return false
	}
	return r.cancelRound()
}

func (e *Engine) RemoveQueuedGroup(ctx context.Context, groupID, itemID string) error {
	e.mu.Lock()
	r := e.groups[groupID]
	e.mu.Unlock()
	if r == nil || !r.removeQueued(itemID) {
		return ErrNotQueued
	}
	it, err := e.Store.Item(ctx, itemID)
	if err != nil {
		return err
	}
	it.Status = domain.ItemCancelled
	if err := e.Writer.Update(ctx, &it); err != nil {
		return err
	}
	e.publishGroupStatus(groupID)
	return nil
}

type groupTarget struct {
	BotID  string `json:"botId"`
	Reason string `json:"reason"`
	By     string `json:"by,omitempty"`
}

var everyoneWords = map[string]bool{"everyone": true, "all": true}

var mentionRE = regexp.MustCompile(`(?:^|[^\pL\pN_@.])@([\pL\pN][\pL\pN_-]*)`)

var codeRE = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`")

func memberRefs(text string, members []domain.Bot) ([]string, bool) {
	text = codeRE.ReplaceAllString(text, " ")
	byWord := map[string]string{}
	for _, b := range members {
		byWord[strings.ToLower(b.Handle)] = b.ID
		if !strings.ContainsAny(b.Name, " \t") {
			if _, taken := byWord[strings.ToLower(b.Name)]; !taken {
				byWord[strings.ToLower(b.Name)] = b.ID
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	everyone := false
	for _, m := range mentionRE.FindAllStringSubmatch(text, -1) {
		w := strings.ToLower(strings.TrimRight(m[1], "-_"))
		if id, ok := byWord[w]; ok {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
			continue
		}
		if everyoneWords[w] {
			everyone = true
		}
	}
	return out, everyone
}

func (e *Engine) route(ctx context.Context, g domain.Group, msg *groupMsg) []groupTarget {
	members := e.memberBots(ctx, g)
	if len(members) == 0 {
		return nil
	}
	ids := map[string]bool{}
	for _, b := range members {
		ids[b.ID] = true
	}
	var named []string
	seen := map[string]bool{}
	everyone := false
	add := func(id string) {
		if ids[id] && !seen[id] {
			seen[id] = true
			named = append(named, id)
		}
	}
	for _, m := range msg.mentions {
		if m.Kind != domain.MentionBot {
			continue
		}
		if everyoneWords[strings.ToLower(m.ID)] && !ids[m.ID] {
			everyone = true
			continue
		}
		if b, err := e.Store.Bot(ctx, strings.TrimPrefix(m.ID, "@")); err == nil {
			add(b.ID)
		}
	}
	typed, all := memberRefs(msg.text, members)
	for _, id := range typed {
		add(id)
	}
	everyone = everyone || all
	var out []groupTarget
	switch {
	case everyone:
		for _, b := range members {
			out = append(out, groupTarget{BotID: b.ID, Reason: reasonEveryone})
		}
	case len(named) > 0:
		for _, id := range named {
			out = append(out, groupTarget{BotID: id, Reason: reasonMention})
		}
	case msg.replyTo != nil && msg.replyTo.Author.Type == domain.AuthorBot && ids[domain.Deref(msg.replyTo.Author.ID)]:
		out = append(out, groupTarget{BotID: domain.Deref(msg.replyTo.Author.ID), Reason: reasonReply})
	case len(quotedBots(msg.quotes, ids)) > 0:
		for _, id := range quotedBots(msg.quotes, ids) {
			out = append(out, groupTarget{BotID: id, Reason: reasonReply})
		}
	default:
		out = append(out, groupTarget{BotID: members[0].ID, Reason: reasonLead})
	}
	return out
}

func (e *Engine) memberBots(ctx context.Context, g domain.Group) []domain.Bot {
	var out []domain.Bot
	for _, id := range g.MemberIDs {
		if b, err := e.Store.Bot(ctx, id); err == nil {
			out = append(out, b)
		}
	}
	return out
}

func (e *Engine) groupSection(ctx context.Context, bot domain.Bot, groupID string) string {
	g, err := e.Store.Group(ctx, groupID)
	if err != nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## This session: the group chat %q\n\n", g.Name)
	b.WriteString("This session is a group chat: the user and the bots below talk in one shared thread. It is separate from your one-to-one conversation with the user; your memory, files, tools and approvals are the same as there.\n\nMembers (the first one leads the group):\n")
	for i, m := range e.memberBots(ctx, g) {
		line := fmt.Sprintf("- @%s: %s", m.Handle, m.Name)
		if m.Role != "" {
			line += ", " + strings.TrimSuffix(m.Role, ".")
		}
		var tags []string
		if i == 0 {
			tags = append(tags, "lead")
		}
		if m.ID == bot.ID {
			tags = append(tags, "you")
		}
		if len(tags) > 0 {
			line += " (" + strings.Join(tags, ", ") + ")"
		}
		b.WriteString(line + "\n")
	}
	b.WriteString(`
How the group works:
- Each of your turns starts with the group messages you have not seen yet (each with its #seq and author), then says why it is your turn.
- Your final message is posted to the group under your name. Write as yourself, short, like in a chat. Do not repeat what others already said; build on it or disagree.
- Writing @handle asks that member to answer: it starts their turn after yours. Use it only when you need them; refer to members by name without @ otherwise. Do not use bot_message for members of this group.
- The user's reactions and replies, search_history, read_history and react work on this group's thread.
`)
	return b.String()
}

var groupContextKinds = []domain.ItemKind{domain.KindUserMessage, domain.KindAssistantMessage}

const groupContextChars = 32000

func (e *Engine) groupTurnText(ctx context.Context, bot domain.Bot, in *input, clock string) string {
	var b strings.Builder
	g, _ := e.Store.Group(ctx, in.groupID)
	fmt.Fprintf(&b, "[%s. Group chat %q.]\n\n", clock, g.Name)

	since := int64(0)
	if !in.groupFresh {
		since, _ = e.Store.LastSeqByBot(ctx, bot.ThreadID, bot.ID, groupContextKinds)
	}
	own := in.itemID
	if in.groupReason == reasonBotMention {
		own = ""
	}
	items, _ := e.itemsSeen(ctx, bot.ID, bot.ThreadID, groupContextKinds, 0, recentMessages+20)
	lines, _ := latestLines(items, groupContextChars, recentMessages, func(it domain.Item) string {
		if notSaid(it) || it.Seq <= since && it.ID != own {
			return ""
		}
		return e.groupLine(ctx, bot, it)
	})
	if len(lines) > 0 {
		b.WriteString("New in the group:\n" + strings.Join(lines, "") + "\n")
	}

	by := ""
	if in.groupBy != "" {
		if fb, err := e.Store.Bot(ctx, in.groupBy); err == nil {
			by = "@" + fb.Handle
		}
	}
	b.WriteString("[")
	switch in.groupReason {
	case reasonMention:
		fmt.Fprintf(&b, "The user addressed you in #%d. Answer it.", in.seq)
	case reasonEveryone:
		fmt.Fprintf(&b, "The user addressed everyone in #%d. Answer it with your own view; add what the others have not said.", in.seq)
	case reasonReply:
		fmt.Fprintf(&b, "The user replied to your message in #%d. Answer it.", in.seq)
	case reasonLead:
		fmt.Fprintf(&b, "#%d is not addressed to anyone in particular. You lead this group, so you answer first.", in.seq)
		if in.groupHandoffs > 0 {
			fmt.Fprintf(&b, " If other members can add something useful that you cannot, name them with @handle (at most %d); they answer after you, in that order, and see your answer. Name nobody when you can answer it well yourself.", in.groupHandoffs)
		}
	case reasonHandoff:
		fmt.Fprintf(&b, "%s, who leads the group, asked you to add to #%d. Add what you know; do not repeat what was said.", by, in.seq)
	case reasonBotMention:
		fmt.Fprintf(&b, "%s addressed you in the group (see their last message). Answer them.", by)
	}
	b.WriteString("]\n")
	return b.String()
}

func (e *Engine) groupLine(ctx context.Context, bot domain.Bot, it domain.Item) string {
	text := strings.TrimSpace(domain.Deref(it.Text))
	var d domain.UserMessageData
	if it.Kind == domain.KindUserMessage {
		d = userData(it)
		if text == "" {
			text = excerptOf(it, 200)
		}
	}
	if text == "" {
		return ""
	}
	line := fmt.Sprintf("#%d %s: %s", it.Seq, e.groupAuthor(ctx, bot, it.Author), domain.Truncate(text, 4000))
	if r := d.ReplyTo; r != nil {
		what := "replying to"
		if r.Quote != "" {
			what = "replying to this part of"
		}
		line += fmt.Sprintf("\n  (%s #%d by %s: %q)", what, r.Seq, e.groupAuthor(ctx, bot, r.Author), replyQuoted(r))
	}
	if len(d.Quotes) > 0 {
		line += "\n  " + strings.ReplaceAll(domain.QuotesLine(d.Quotes), "\n", "\n  ")
	}
	return line + "\n"
}

func (e *Engine) groupAuthor(ctx context.Context, bot domain.Bot, a domain.Author) string {
	switch a.Type {
	case domain.AuthorUser:
		return "User"
	case domain.AuthorBot:
		id := domain.Deref(a.ID)
		if id == bot.ID {
			return "You"
		}
		if b, err := e.Store.Bot(ctx, id); err == nil {
			return b.Name + " (@" + b.Handle + ")"
		}
		return domain.Deref(a.Name)
	}
	if n := domain.Deref(a.Name); n != "" {
		return n
	}
	return "Acorn"
}
