package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/threads"
)

// currentHops is the chain length of the input a bot is working on.
func (e *Engine) currentHops(ctx context.Context, botID string) int {
	if a := e.existingActor(CallerKey(ctx, botID, "", "")); a != nil {
		if in := a.currentInput(); in != nil {
			return in.hops
		}
	}
	return 0
}

// SendBotMessage sends text from one bot to another. It writes an "out"
// item in the sender's thread and an "in" item in the receiver's thread,
// and queues a turn for the receiver.
func (e *Engine) SendBotMessage(ctx context.Context, fromBotID, to, text string, expectReply bool) (domain.Item, error) {
	from, err := e.Store.Bot(ctx, fromBotID)
	if err != nil {
		return domain.Item{}, err
	}
	target, err := e.Store.Bot(ctx, strings.TrimPrefix(to, "@"))
	if err != nil {
		return domain.Item{}, err
	}
	if target.ID == from.ID {
		return domain.Item{}, ErrSelf
	}
	if strings.TrimSpace(text) == "" {
		return domain.Item{}, errors.New("the message is empty")
	}
	hops := e.currentHops(ctx, from.ID) + 1
	if hops > e.cfg.HopLimit {
		return domain.Item{}, ErrHopLimit
	}
	if !e.pairs.allow(from.ID, target.ID, e.cfg.Now()) {
		return domain.Item{}, ErrBotRateLimit
	}
	turnID := domain.StrPtr(e.CurrentTurn(CallerKey(ctx, from.ID, "", "")))
	outID, inID := domain.NewID(), domain.NewID()
	behind, err := e.readersBehind(ctx, from.ID)
	if err != nil {
		return domain.Item{}, err
	}
	out := domain.Item{ID: outID, ThreadID: from.ThreadID, TurnID: turnID, Kind: domain.KindBotMessage,
		Author: threads.BotAuthor(from), Status: domain.ItemDone, Text: &text,
		Data: domain.MustJSON(domain.BotMessageData{FromBotID: from.ID, ToBotID: target.ID, Direction: "out",
			ExpectsReply: expectReply, PeerItemID: &inID, Behind: behind})}
	if err := e.Writer.Create(ctx, &out); err != nil {
		return out, err
	}
	in := domain.Item{ID: inID, ThreadID: target.ThreadID, Kind: domain.KindBotMessage,
		Author: threads.BotAuthor(from), Status: domain.ItemQueued, Text: &text,
		Data: domain.MustJSON(domain.BotMessageData{FromBotID: from.ID, ToBotID: target.ID, Direction: "in",
			ExpectsReply: expectReply, PeerItemID: &outID, Behind: behind})}
	if err := e.Writer.Create(ctx, &in); err != nil {
		return out, err
	}
	if e.Approvals != nil {
		e.Approvals.PassMarks(ctx, CallerKey(ctx, from.ID, "", ""), target.ID, target.ID)
	}
	e.actorFor(target.ID).enqueue(&input{kind: triggerBot, itemID: in.ID, seq: in.Seq, text: text,
		fromBotID: from.ID, expectsReply: expectReply, replyToItemID: outID, hops: hops})
	return out, nil
}

// BotReply answers a bot message (an "in" bot_message item of the replying
// bot's thread) explicitly. The automatic reply for that message is then
// skipped.
func (e *Engine) BotReply(ctx context.Context, botID, toItemID, text string) (domain.Item, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return domain.Item{}, err
	}
	orig, err := e.Store.Item(ctx, toItemID)
	if err != nil || orig.ThreadID != bot.ThreadID || orig.Kind != domain.KindBotMessage {
		return domain.Item{}, errors.New("that item is not a message from another bot in your thread")
	}
	var d domain.BotMessageData
	_ = json.Unmarshal(orig.Data, &d)
	if d.Direction != "in" {
		return domain.Item{}, errors.New("you can only reply to messages you received")
	}
	if strings.TrimSpace(text) == "" {
		return domain.Item{}, errors.New("the reply is empty")
	}
	hops := e.currentHops(ctx, bot.ID) + 1
	if hops > e.cfg.HopLimit {
		return domain.Item{}, ErrHopLimit
	}
	if !e.pairs.allow(bot.ID, d.FromBotID, e.cfg.Now()) {
		return domain.Item{}, ErrBotRateLimit
	}
	if a := e.existingActor(bot.ID); a != nil {
		if in := a.currentInput(); in != nil && in.itemID == toItemID {
			a.mu.Lock()
			in.replied = true
			a.mu.Unlock()
		}
	}
	outID := domain.NewID()
	out := domain.Item{ID: outID, ThreadID: bot.ThreadID, TurnID: domain.StrPtr(e.CurrentTurn(CallerKey(ctx, bot.ID, "", ""))), Kind: domain.KindBotMessage,
		Author: threads.BotAuthor(bot), Status: domain.ItemDone, Text: &text,
		Data: domain.MustJSON(domain.BotMessageData{FromBotID: bot.ID, ToBotID: d.FromBotID, Direction: "out",
			ReplyToItemID: &toItemID})}
	if err := e.Writer.Create(ctx, &out); err != nil {
		return out, err
	}
	e.deliverReply(ctx, bot, d.FromBotID, text, domain.Deref(d.PeerItemID), outID, hops)
	return out, nil
}

// deliverReply puts a reply from `from` into the recipient's thread
// (replyToItemID is the recipient's original out item) and queues a turn,
// unless the chain is too long.
func (e *Engine) deliverReply(ctx context.Context, from domain.Bot, toBotID, text, replyToItemID, peerItemID string, hops int) {
	to, err := e.Store.Bot(ctx, toBotID)
	if err != nil {
		return
	}
	status := domain.ItemQueued
	limited := hops > e.cfg.HopLimit
	if limited {
		status = domain.ItemDone
	}
	it := domain.Item{ThreadID: to.ThreadID, Kind: domain.KindBotMessage, Author: threads.BotAuthor(from),
		Status: status, Text: &text,
		Data: domain.MustJSON(domain.BotMessageData{FromBotID: from.ID, ToBotID: to.ID, Direction: "in",
			ReplyToItemID: domain.StrPtr(replyToItemID), PeerItemID: domain.StrPtr(peerItemID)})}
	if err := e.Writer.Create(ctx, &it); err != nil {
		return
	}
	if limited {
		note := "Bot conversation paused: too many messages in a row. Write to the bot to continue."
		sys := domain.Item{ThreadID: to.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(), Status: domain.ItemDone,
			Text: &note, Data: domain.MustJSON(domain.SystemData{Level: "warning", Code: domain.Ptr("hop_limit")})}
		_ = e.Writer.Create(ctx, &sys)
		return
	}
	if e.Approvals != nil {
		e.Approvals.PassMarks(ctx, CallerKey(ctx, from.ID, "", ""), to.ID, to.ID)
	}
	e.actorFor(to.ID).enqueue(&input{kind: triggerBot, itemID: it.ID, seq: it.Seq, text: text,
		fromBotID: from.ID, hops: hops, replyToItemID: peerItemID})
}
