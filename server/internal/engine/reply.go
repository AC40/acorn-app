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

var ErrBadReply = errors.New("invalid reply")

const (
	replyExcerptRunes   = 200
	replyPromptRunes    = 160
	ReplyPartRunes      = 4000
	reactionQuoteRunes  = 60
	maxReactionsInLine  = 3
	reactionsSeenPrefix = "reactions_seen:"
)

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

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
		if strings.TrimSpace(quote) == "" {
			return nil, fmt.Errorf("%w: only messages can be quoted", ErrBadReply)
		}
	default:
		return nil, fmt.Errorf("%w: only messages can be quoted", ErrBadReply)
	}
	ref := &domain.ReplyRef{ItemID: it.ID, Seq: it.Seq, Author: it.Author, Excerpt: excerptOf(it, replyExcerptRunes)}
	if quote = strings.TrimSpace(quote); quote != "" {
		ref.Quote = domain.Truncate(quote, ReplyPartRunes)
		ref.Excerpt = domain.Truncate(oneLine(quote), replyExcerptRunes)
	}
	return ref, nil
}

func replyQuoted(r *domain.ReplyRef) string {
	if r.Quote != "" {
		return r.Quote
	}
	return domain.Truncate(r.Excerpt, replyPromptRunes)
}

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

type toldReactions struct {
	key         string
	since, upTo time.Time
}

func (e *Engine) setReactionsTold(ctx context.Context, key string, upTo time.Time) {
	if key == "" {
		return
	}
	if err := e.Store.SetSetting(ctx, key, upTo.UTC().Format(time.RFC3339Nano)); err != nil {
		e.Log.Error("engine: save a state", "key", key, "err", err)
	}
}

func (e *Engine) reactionLine(ctx context.Context, bot domain.Bot) (string, toldReactions) {
	s := domain.ChatSession(bot.ID)
	if g, err := e.Store.GroupByThread(ctx, bot.ThreadID); err == nil {
		s = domain.GroupSession(bot.ID, g.ID)
	}
	key := reactionsSeenPrefix + s.String()
	told := toldReactions{key: key, upTo: domain.Now()}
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
			continue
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
