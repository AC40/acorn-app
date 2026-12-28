package engine

import (
	"context"
	"encoding/json"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/threads"
)

type message struct {
	itemID string
	seq    int64
	text   string

	attachments []domain.AttachmentRef
	voice       bool
	mentions    []domain.Mention
	replyTo     *domain.ReplyRef
	quotes      []domain.Quote
	source      *domain.MessageSource
	prepared    bool
	others      string
}

func userMessage(it domain.Item) message {
	d := userData(it)
	return message{itemID: it.ID, seq: it.Seq, text: domain.Deref(it.Text), attachments: d.Attachments, voice: d.Voice,
		mentions: d.Mentions, replyTo: d.ReplyTo, quotes: d.Quotes, source: d.Source, prepared: d.Prepared, others: d.Others}
}

func (e *Engine) checkMessage(ctx context.Context, threadID string, m MessageInput) (message, error) {
	out := message{text: m.Text, attachments: domain.NonNil(m.Attachments), voice: m.Voice, source: m.Source, prepared: m.NotTypedByUser, others: m.WordsOfOthersIn}
	if m.Empty() {
		return out, errors.New("the message is empty")
	}
	var err error
	if out.mentions, err = cleanMentions(m.Mentions); err != nil {
		return out, err
	}
	place := domain.Bot{ThreadID: threadID}
	if out.replyTo, err = e.replyRef(ctx, place, m.ReplyTo, m.ReplyQuote); err != nil {
		return out, err
	}
	out.quotes, err = e.quoteRefs(ctx, place, m.Quotes)
	return out, err
}

func (e *Engine) newMessage(ctx context.Context, threadID string, m MessageInput) (it domain.Item, msg message, repeat bool, err error) {
	if it, ok := e.sentBefore(ctx, threadID, m.ClientID); ok {
		return it, msg, true, nil
	}
	if msg, err = e.checkMessage(ctx, threadID, m); err != nil {
		return it, msg, false, err
	}
	it = domain.Item{ThreadID: threadID, Kind: domain.KindUserMessage, Author: threads.UserAuthor(), Status: domain.ItemQueued, Text: &m.Text,
		Data: domain.MustJSON(domain.UserMessageData{Attachments: msg.attachments, Prepared: msg.prepared, Others: msg.others, Voice: msg.voice,
			ClientID: domain.StrPtr(m.ClientID), Mentions: msg.mentions, ReplyTo: msg.replyTo, Quotes: msg.quotes, Source: msg.source})}
	repeat, err = e.Writer.CreateOnce(ctx, &it, m.ClientID)
	msg.itemID, msg.seq = it.ID, it.Seq
	return it, msg, repeat, err
}

func userData(it domain.Item) domain.UserMessageData {
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	return d
}
