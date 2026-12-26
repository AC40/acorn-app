package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// ErrBadReply is returned for a reply to a message the server cannot quote.
var ErrBadReply = errors.New("invalid reply")

// Lengths of quoted text.
const (
	replyExcerptRunes   = 200  // stored with the message, shown in the quote bar
	replyPromptRunes    = 160  // what the brain gets
	replyPartRunes      = 4000 // a part the user selected: stored and given to the brain in full
	reactionQuoteRunes  = 60
	maxReactionsInLine  = 3
	reactionsSeenPrefix = "reactions_seen:"
)

// oneLine collapses white space, so a quote stays on one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// replyRef checks the message a new user message answers and makes the
// reference stored with it. The quoted item must be a message of the same
// thread. quote is the part of it the user selected, as shown on screen
// (without Markdown marks, so it is not looked up in the item); "" for all.
func (e *Engine) replyRef(ctx context.Context, bot domain.Bot, itemID, quote string) (*domain.ReplyRef, error) {
	if itemID == "" {
		return nil, nil
	}
	it, err := e.Store.Item(ctx, itemID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: the quoted message does not exist", ErrBadReply)
		}
		return nil, err
	}
	if it.ThreadID != bot.ThreadID {
		return nil, fmt.Errorf("%w: the quoted message is in another thread", ErrBadReply)
	}
	switch it.Kind {
	case domain.KindUserMessage, domain.KindAssistantMessage, domain.KindBotMessage, domain.KindRoutineRun:
	case domain.KindToolCall, domain.KindTasks:
		// The answer to an inbox note: it points at the notify_user call (or at
		// the card of the background task that sent it) and
		// brings the text of the note as the quote.
		if strings.TrimSpace(quote) == "" {
			return nil, fmt.Errorf("%w: only messages can be quoted", ErrBadReply)
		}
	default:
		return nil, fmt.Errorf("%w: only messages can be quoted", ErrBadReply)
	}
	ref := &domain.ReplyRef{ItemID: it.ID, Seq: it.Seq, Author: it.Author, Excerpt: excerptOf(it, replyExcerptRunes)}
	if quote = strings.TrimSpace(quote); quote != "" {
		ref.Quote = domain.Truncate(quote, replyPartRunes)
		ref.Excerpt = domain.Truncate(oneLine(quote), replyExcerptRunes)
	}
	return ref, nil
}

// replyQuoted is the quoted text the brain gets: a selected part in full,
// else the start of the message.
func replyQuoted(r *domain.ReplyRef) string {
	if r.Quote != "" {
		return r.Quote
	}
	return domain.Truncate(r.Excerpt, replyPromptRunes)
}

// excerptOf is the start of an item's text on one line.
func excerptOf(it domain.Item, n int) string {
	text := oneLine(domain.Deref(it.Text))
	if text == "" && it.Kind == domain.KindUserMessage {
		var d domain.UserMessageData
		if json.Unmarshal(it.Data, &d) == nil && len(d.Attachments) > 0 {
			text = "Attachment: " + d.Attachments[0].Name
		} else if domain.HasComment(d.Quotes) {
			for _, q := range d.Quotes {
				if text = oneLine(q.Comment); text != "" {
					break
				}
			}
		}
	}
	return domain.Truncate(text, n)
}

// authorPhrase names the author of a quoted item from the bot's side.
func (e *Engine) authorPhrase(ctx context.Context, bot domain.Bot, a domain.Author) string {
	switch a.Type {
	case domain.AuthorUser:
		return "the user's own earlier message"
	case domain.AuthorBot:
		if domain.Deref(a.ID) == bot.ID {
			return "your message"
		}
		if b, err := e.Store.Bot(ctx, domain.Deref(a.ID)); err == nil {
			return "the message of bot @" + b.Handle
		}
		if n := domain.Deref(a.Name); n != "" {
			return "the message of bot " + n
		}
		return "a bot's message"
	case domain.AuthorRoutine:
		return "the prompt of routine \"" + domain.Deref(a.Name) + "\""
	}
	return "an earlier message"
}

// replyLine tells the brain which message the user answers. "" for none.
func (e *Engine) replyLine(ctx context.Context, bot domain.Bot, r *domain.ReplyRef) string {
	if r == nil {
		return ""
	}
	what := ""
	if r.Quote != "" {
		what = "this part of "
	}
	return fmt.Sprintf("[The user replies to %s%s (#%d): %q]\n\n", what, e.authorPhrase(ctx, bot, r.Author), r.Seq, replyQuoted(r))
}

// toldReactions says which reactions a prompt tells: those from since to upTo.
type toldReactions struct {
	key         string // "" = the prompt tells of none
	since, upTo time.Time
}

// setReactionsTold remembers up to when the bot knows the reactions.
func (e *Engine) setReactionsTold(ctx context.Context, key string, upTo time.Time) {
	if key == "" {
		return
	}
	// Not as JSON (saveState): earlier versions wrote the time alone.
	if err := e.Store.SetSetting(ctx, key, upTo.UTC().Format(time.RFC3339Nano)); err != nil {
		e.Log.Error("engine: save a state", "key", key, "err", err)
	}
}

// reactionLine reports the user's reactions to the bot's messages that it was
// not told of yet, in one short line ("" when there are none).
func (e *Engine) reactionLine(ctx context.Context, bot domain.Bot) (string, toldReactions) {
	s := domain.ChatSession(bot.ID)
	if g, err := e.Store.GroupByThread(ctx, bot.ThreadID); err == nil {
		s = domain.GroupSession(bot.ID, g.ID) // a group's thread is counted apart
	}
	key := reactionsSeenPrefix + s.String()
	told := toldReactions{key: key, upTo: domain.Now()} // reactions carry real times
	v, err := e.Store.Setting(ctx, key)
	if err != nil {
		return "", toldReactions{}
	}
	if v != "" {
		told.since, _ = time.Parse(time.RFC3339Nano, v)
	}
	items, err := e.Store.ItemsReactedSince(ctx, bot.ThreadID, told.since, 20)
	if err != nil {
		return "", toldReactions{}
	}
	var parts []string
	for _, it := range items {
		if it.Author.Type != domain.AuthorBot || domain.Deref(it.Author.ID) != bot.ID {
			continue // only reactions to the bot's own messages
		}
		var emoji []string
		for _, r := range it.Reactions {
			if r.Author.Type == domain.AuthorUser && r.CreatedAt.After(told.since) {
				emoji = append(emoji, r.Emoji)
			}
		}
		if len(emoji) == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s to %q", strings.Join(emoji, ""), excerptOf(it, reactionQuoteRunes)))
	}
	if len(parts) == 0 {
		return "", told
	}
	more := ""
	if len(parts) > maxReactionsInLine {
		more = fmt.Sprintf(" and %d more", len(parts)-maxReactionsInLine)
		parts = parts[len(parts)-maxReactionsInLine:]
	}
	return "[The user reacted to your messages: " + strings.Join(parts, "; ") + more + ".]\n\n", told
}
