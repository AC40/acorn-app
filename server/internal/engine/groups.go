package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/threads"
)

// Group chats: one thread, the user and 2–10 bots. Every member runs a
// session of its own for the group (actor key botID@groupID), apart from
// its one-to-one thread. A group runner takes the user's messages one at a
// time, decides who answers (route) and runs the members' turns one after
// the other, so each sees what the earlier ones said.

// GroupHeader carries the group id on the MCP requests of a bot's session
// in a group, so that its tools act in the group's thread.
const GroupHeader = "X-Acorn-Group"

// ErrBadGroup wraps group validation errors; the text is for people.
var ErrBadGroup = errors.New("invalid group")

// Why a member answers in a group round.
const (
	reasonMention    = "mention"     // the user named it
	reasonEveryone   = "everyone"    // the user wrote @everyone
	reasonReply      = "reply"       // the user replied to its message
	reasonLead       = "lead"        // plain message: the lead answers first and routes
	reasonHandoff    = "handoff"     // the lead named it
	reasonBotMention = "bot_mention" // another member named it in its answer
)

// actorKey is the key of a bot's actor: its id for its own thread, id@group
// for its session in a group.
func actorKey(botID, groupID string) string { return botID + groupSuffix(groupID) }

func groupSuffix(groupID string) string {
	if groupID == "" {
		return ""
	}
	return "@" + groupID
}

func splitKey(key string) (botID, groupID string) {
	botID, groupID, _ = strings.Cut(key, "@")
	return botID, groupID
}

// SessionKey is the actor key for a tool call: the bot, or the bot in a
// group when its session sent the group header.
func SessionKey(botID, groupID string) string { return actorKey(botID, groupID) }

func isMember(g domain.Group, botID string) bool {
	for _, m := range g.MemberIDs {
		if m == botID {
			return true
		}
	}
	return false
}

// --- CRUD ---

// Groups lists the live groups with their status.
func (e *Engine) Groups(ctx context.Context) ([]domain.Group, error) {
	gs, err := e.Store.Groups(ctx)
	if err != nil {
		return nil, err
	}
	for i := range gs {
		gs[i].Status = e.GroupStatusOf(gs[i].ID)
	}
	return gs, nil
}

// Group returns one live group with its status.
func (e *Engine) Group(ctx context.Context, id string) (domain.Group, error) {
	g, err := e.Store.Group(ctx, id)
	if err == nil {
		g.Status = e.GroupStatusOf(g.ID)
	}
	return g, err
}

// cleanMembers checks a member list: 2–10 live bots, each once.
func (e *Engine) cleanMembers(ctx context.Context, ids []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		b, err := e.Store.Bot(ctx, strings.TrimPrefix(strings.TrimSpace(id), "@"))
		if err != nil {
			return nil, fmt.Errorf("%w: there is no bot %q", ErrBadGroup, id)
		}
		if !seen[b.ID] {
			seen[b.ID] = true
			out = append(out, b.ID)
		}
	}
	if len(out) < domain.GroupMinMembers || len(out) > domain.GroupMaxMembers {
		return nil, fmt.Errorf("%w: a group has %d to %d bots", ErrBadGroup, domain.GroupMinMembers, domain.GroupMaxMembers)
	}
	return out, nil
}

func cleanMaxAnswers(n *int, def int) (int, error) {
	if n == nil {
		return def, nil
	}
	if *n < 1 || *n > domain.GroupMaxMembers {
		return 0, fmt.Errorf("%w: maxAnswers is 1 to %d", ErrBadGroup, domain.GroupMaxMembers)
	}
	return *n, nil
}

// groupNameMax is the most characters of a group's name.
const groupNameMax = 80

// defaultGroupName joins the members' names: "Ana, Ben and Cy".
func (e *Engine) defaultGroupName(ctx context.Context, ids []string) string {
	var names []string
	for _, id := range ids {
		if b, err := e.Store.Bot(ctx, id); err == nil {
			names = append(names, b.Name)
		}
	}
	return joinNames(names)
}

// joinNames is "Ana, Ben and Cy" or "Ana, Ben, Cy and 2 more". Long names
// leave fewer of them, so that it is never longer than a name may be. The
// apps show the same name before the group is made (BotGroup.defaultName).
func joinNames(names []string) string {
	if len(names) == 0 {
		return "Group"
	}
	for shown := min(len(names), 3); shown >= 1; shown-- {
		name := strings.Join(names[:shown], ", ")
		if rest := len(names) - shown; rest > 0 {
			name += fmt.Sprintf(" and %d more", rest)
		} else if shown > 1 {
			name = strings.Join(names[:shown-1], ", ") + " and " + names[shown-1]
		}
		if len([]rune(name)) <= groupNameMax {
			return name
		}
	}
	more := ""
	if len(names) > 1 {
		more = fmt.Sprintf(" and %d more", len(names)-1)
	}
	return string([]rune(names[0])[:groupNameMax-1-len(more)]) + "…" + more
}

// CreateGroup makes a group with its thread.
func (e *Engine) CreateGroup(ctx context.Context, in domain.GroupInput) (domain.Group, error) {
	members, err := e.cleanMembers(ctx, in.MemberIDs)
	if err != nil {
		return domain.Group{}, err
	}
	maxAnswers, err := cleanMaxAnswers(in.MaxAnswers, domain.GroupDefaultMaxAnswers)
	if err != nil {
		return domain.Group{}, err
	}
	name := strings.TrimSpace(domain.Deref(in.Name))
	if name == "" {
		name = e.defaultGroupName(ctx, members)
	}
	if len([]rune(name)) > groupNameMax {
		return domain.Group{}, fmt.Errorf("%w: the name is longer than 80 characters", ErrBadGroup)
	}
	now := domain.Now()
	g := domain.Group{ID: domain.NewID(), Name: name, MemberIDs: members, MaxAnswers: maxAnswers,
		ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := e.Store.CreateGroup(ctx, g); err != nil {
		return g, err
	}
	out, err := e.Group(ctx, g.ID)
	if err == nil {
		e.Bus.Publish(events.TypeGroupUpdated, out)
	}
	return out, err
}

// UpdateGroup changes the name, the members (in order, the first leads) or
// the number of answers.
func (e *Engine) UpdateGroup(ctx context.Context, id string, in domain.GroupInput) (domain.Group, error) {
	g, err := e.Store.Group(ctx, id)
	if err != nil {
		return g, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return g, fmt.Errorf("%w: the name is empty", ErrBadGroup)
		}
		if len([]rune(name)) > groupNameMax {
			return g, fmt.Errorf("%w: the name is longer than 80 characters", ErrBadGroup)
		}
		g.Name = name
	}
	var removed []string
	if in.MemberIDs != nil {
		members, err := e.cleanMembers(ctx, in.MemberIDs)
		if err != nil {
			return g, err
		}
		keep := map[string]bool{}
		for _, m := range members {
			keep[m] = true
		}
		for _, m := range g.MemberIDs {
			if !keep[m] {
				removed = append(removed, m)
			}
		}
		g.MemberIDs = members
	}
	if g.MaxAnswers, err = cleanMaxAnswers(in.MaxAnswers, g.MaxAnswers); err != nil {
		return g, err
	}
	g.UpdatedAt = domain.Now()
	if err := e.Store.UpdateGroup(ctx, g); err != nil {
		return g, err
	}
	for _, m := range removed {
		e.stopActor(actorKey(m, g.ID))
	}
	out, err := e.Group(ctx, g.ID)
	if err == nil {
		e.Bus.Publish(events.TypeGroupUpdated, out)
	}
	return out, err
}

// AddGroupMember adds a bot at the end of a group.
func (e *Engine) AddGroupMember(ctx context.Context, id, botID string) (domain.Group, error) {
	g, err := e.Store.Group(ctx, id)
	if err != nil {
		return g, err
	}
	return e.UpdateGroup(ctx, id, domain.GroupInput{MemberIDs: append(append([]string{}, g.MemberIDs...), botID)})
}

// RemoveGroupMember takes a bot out of a group (a group keeps at least two).
func (e *Engine) RemoveGroupMember(ctx context.Context, id, botID string) (domain.Group, error) {
	g, err := e.Store.Group(ctx, id)
	if err != nil {
		return g, err
	}
	b, err := e.Store.Bot(ctx, strings.TrimPrefix(botID, "@"))
	if err != nil {
		return g, err
	}
	if !isMember(g, b.ID) {
		return g, fmt.Errorf("%w: %s is not in this group", ErrBadGroup, b.Name)
	}
	var keep []string
	for _, m := range g.MemberIDs {
		if m != b.ID {
			keep = append(keep, m)
		}
	}
	return e.UpdateGroup(ctx, id, domain.GroupInput{MemberIDs: keep})
}

// DeleteGroup stops the group's work and removes it. Its bots stay; their
// sessions for the group are forgotten. The thread stays in the database.
func (e *Engine) DeleteGroup(ctx context.Context, id string) error {
	g, err := e.Store.Group(ctx, id)
	if err != nil {
		return err
	}
	if err := e.Store.DeleteGroup(ctx, g.ID, domain.Now()); err != nil {
		return err
	}
	e.stopGroup(g.ID)
	if e.Approvals != nil {
		e.Approvals.CancelPendingInThread(ctx, g.ThreadID)
	}
	_ = e.Store.DeleteGroupSessions(ctx, g.ID)
	e.Bus.Publish(events.TypeGroupDeleted, map[string]string{"id": g.ID})
	return nil
}

// stopGroup ends the group's runner and its members' sessions in it.
func (e *Engine) stopGroup(groupID string) {
	e.mu.Lock()
	r := e.groups[groupID]
	delete(e.groups, groupID)
	var stop []*actor
	for k, a := range e.actors {
		if a.groupID == groupID {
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
}

func (e *Engine) stopActor(key string) {
	e.mu.Lock()
	a := e.actors[key]
	delete(e.actors, key)
	e.mu.Unlock()
	if a != nil {
		a.stop()
	}
}

// removeFromGroups takes a deleted bot out of its groups. A group left with
// no member is deleted; one with a single member stays (the user adds
// another to go on).
func (e *Engine) removeFromGroups(ctx context.Context, botID string) {
	gs, err := e.Store.GroupsOfBot(ctx, botID)
	if err != nil {
		return
	}
	for _, g := range gs {
		var keep []string
		for _, m := range g.MemberIDs {
			if m != botID {
				keep = append(keep, m)
			}
		}
		if len(keep) == 0 {
			_ = e.DeleteGroup(ctx, g.ID)
			continue
		}
		g.MemberIDs, g.UpdatedAt = keep, domain.Now()
		if err := e.Store.UpdateGroup(ctx, g); err == nil {
			if out, err := e.Group(ctx, g.ID); err == nil {
				e.Bus.Publish(events.TypeGroupUpdated, out)
			}
		}
	}
	_ = e.Store.DeleteRuntimeSessions(ctx, botID, "")
}

// --- messages ---

// SendGroupMessage adds a user message to a group's thread and queues it.
func (e *Engine) SendGroupMessage(ctx context.Context, groupID string, m MessageInput) (domain.Item, error) {
	g, err := e.Store.Group(ctx, groupID)
	if err != nil {
		return domain.Item{}, err
	}
	if it, ok := e.sentBefore(ctx, g.ThreadID, m.ClientID); ok {
		return it, nil
	}
	if m.Empty() {
		return domain.Item{}, errors.New("the message is empty")
	}
	mentions, err := cleanMentions(m.Mentions)
	if err != nil {
		return domain.Item{}, err
	}
	reply, err := e.replyRef(ctx, domain.Bot{ThreadID: g.ThreadID}, m.ReplyTo, m.ReplyQuote)
	if err != nil {
		return domain.Item{}, err
	}
	quotes, err := e.quoteRefs(ctx, domain.Bot{ThreadID: g.ThreadID}, m.Quotes)
	if err != nil {
		return domain.Item{}, err
	}
	data := domain.UserMessageData{Attachments: domain.NonNil(m.Attachments), Prepared: m.Prepared, Others: m.Others, Voice: m.Voice, ClientID: domain.StrPtr(m.ClientID),
		Mentions: mentions, ReplyTo: reply, Quotes: quotes}
	it := domain.Item{ThreadID: g.ThreadID, Kind: domain.KindUserMessage, Author: threads.UserAuthor(),
		Status: domain.ItemQueued, Text: domain.Ptr(m.Text), Data: domain.MustJSON(data)}
	if repeat, err := e.Writer.CreateOnce(ctx, &it, m.ClientID); err != nil || repeat {
		return it, err
	}
	_ = e.Store.MarkRead(ctx, g.ThreadID, it.Seq)
	e.groupRunnerFor(g.ID).enqueue(&groupMsg{itemID: it.ID, seq: it.Seq, text: m.Text, attachments: m.Attachments,
		voice: m.Voice, mentions: mentions, replyTo: reply, quotes: quotes})
	return it, nil
}

func groupMsgFromItem(it domain.Item) *groupMsg {
	in, _ := inputFromItem(context.Background(), nil, it)
	return &groupMsg{itemID: it.ID, seq: it.Seq, text: in.text, attachments: in.attachments, voice: in.voice,
		mentions: in.mentions, replyTo: in.replyTo, quotes: in.quotes}
}

// CancelGroup stops the member that is answering and the rest of the
// round. It reports whether anything was running.
func (e *Engine) CancelGroup(ctx context.Context, groupID string) bool {
	e.mu.Lock()
	r := e.groups[groupID]
	e.mu.Unlock()
	if r == nil {
		return false
	}
	return r.cancelRound()
}

// RemoveQueuedGroup removes a waiting user message from a group's queue.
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

// --- routing ---

type groupTarget struct {
	botID, reason, by string
}

var everyoneWords = map[string]bool{"everyone": true, "all": true}

// mentionRE finds @words; the @ must start the text or follow a character
// that is not part of a word (so mail addresses do not count).
var mentionRE = regexp.MustCompile(`(?:^|[^\pL\pN_@.])@([\pL\pN][\pL\pN_-]*)`)

// codeRE removes code (fenced and inline): an @ in code addresses nobody.
var codeRE = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`")

// memberRefs returns the members named with @handle or @name in text, in
// order of their first mention, and whether @everyone (or @all) is there.
// A member whose handle or name is "everyone" or "all" wins over the alias.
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

// route decides who answers a user message in a group, in order:
//  1. members the user named (@name chips or typed @handle), or all of
//     them for @everyone;
//  2. else, for a reply to a member's message, that member;
//  3. else the lead (the first member), who answers first and may name up
//     to maxAnswers-1 others to add to it.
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
			out = append(out, groupTarget{botID: b.ID, reason: reasonEveryone})
		}
	case len(named) > 0:
		for _, id := range named {
			out = append(out, groupTarget{botID: id, reason: reasonMention})
		}
	case msg.replyTo != nil && msg.replyTo.Author.Type == domain.AuthorBot && ids[domain.Deref(msg.replyTo.Author.ID)]:
		out = append(out, groupTarget{botID: domain.Deref(msg.replyTo.Author.ID), reason: reasonReply})
	case len(quotedBots(msg.quotes, ids)) > 0:
		for _, id := range quotedBots(msg.quotes, ids) {
			out = append(out, groupTarget{botID: id, reason: reasonReply})
		}
	default:
		out = append(out, groupTarget{botID: members[0].ID, reason: reasonLead})
	}
	return out
}

// memberBots returns the group's live member bots in order.
func (e *Engine) memberBots(ctx context.Context, g domain.Group) []domain.Bot {
	var out []domain.Bot
	for _, id := range g.MemberIDs {
		if b, err := e.Store.Bot(ctx, id); err == nil {
			out = append(out, b)
		}
	}
	return out
}

// --- prompts ---

// groupSection is added to the system prompt of a bot's session in a group.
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

// groupContextKinds are the items a member reads of the group.
var groupContextKinds = []string{domain.KindUserMessage, domain.KindAssistantMessage}

// groupContextChars caps the transcript a group turn carries (~8k tokens).
const groupContextChars = 32000

// groupTurnText is the text of a member's group turn: the clock, the
// messages it has not seen, and why it is its turn.
func (e *Engine) groupTurnText(ctx context.Context, bot domain.Bot, in *input, clock string) string {
	var b strings.Builder
	g, _ := e.Store.Group(ctx, in.groupID)
	fmt.Fprintf(&b, "[%s. Group chat %q.]\n\n", clock, g.Name)

	// A session that already holds the group sees what came after its last
	// message; a new one gets the recent stretch.
	since := int64(0)
	if !in.groupFresh {
		since, _ = e.Store.LastSeqByBot(ctx, bot.ThreadID, bot.ID, groupContextKinds)
	}
	items, _ := e.itemsSeen(ctx, bot.ID, bot.ThreadID, groupContextKinds, 0, e.cfg.RecentMessages+20)
	var lines []string
	budget := groupContextChars
	for i := len(items) - 1; i >= 0 && len(lines) < e.cfg.RecentMessages; i-- {
		it := items[i]
		if it.Seq <= since {
			break
		}
		if it.Status == domain.ItemQueued && it.ID != in.itemID || it.Status == domain.ItemCancelled {
			continue
		}
		text := strings.TrimSpace(domain.Deref(it.Text))
		if text == "" {
			if it.Kind == domain.KindUserMessage {
				text = excerptOf(it, 200)
			}
			if text == "" {
				continue
			}
		}
		line := fmt.Sprintf("#%d %s: %s", it.Seq, e.groupAuthor(ctx, bot, it.Author), domain.Truncate(text, 4000))
		if it.Kind == domain.KindUserMessage {
			if d := userData(it); d.ReplyTo != nil {
				what := "replying to"
				if d.ReplyTo.Quote != "" {
					what = "replying to this part of"
				}
				line += fmt.Sprintf("\n  (%s #%d by %s: %q)", what, d.ReplyTo.Seq, e.groupAuthor(ctx, bot, d.ReplyTo.Author), replyQuoted(d.ReplyTo))
			}
			if q := userData(it).Quotes; len(q) > 0 {
				line += "\n  " + strings.ReplaceAll(domain.QuotesLine(q), "\n", "\n  ")
			}
		}
		if budget -= len(line); budget < 0 {
			break
		}
		lines = append(lines, line)
	}
	if len(lines) > 0 {
		b.WriteString("New in the group:\n")
		for i := len(lines) - 1; i >= 0; i-- {
			b.WriteString(lines[i] + "\n")
		}
		b.WriteString("\n")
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

// groupAuthor names an author in a group transcript.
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
