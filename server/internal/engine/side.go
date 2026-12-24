package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
)

// Side questions. The user asks a bot something without disturbing the work
// in its chat: the question gets a thread and a session of its own (actor
// key botID@side:<id>) that starts with what the chat holds now. The chat
// learns nothing of it, unless the user moves it there.

// ErrSideBusy: the bot still answers in the side chat.
var ErrSideBusy = errors.New("the bot is still answering")

const sideIDEnv = "ACORN_SIDE_ID"

func sideKey(botID, sideID string) string { return tools.SideSessionOf(botID, sideID) }

func (e *Engine) sideOut(r store.SideRecord) domain.SideChat {
	s := r.SideChat
	s.Status = domain.BotStatus{State: domain.StateIdle, Queue: []string{}}
	if a := e.existingActor(sideKey(r.BotID, r.ID)); a != nil {
		s.Status = a.status()
	}
	return s
}

// Side returns the open side chat of a bot (store.ErrNotFound = none).
func (e *Engine) Side(ctx context.Context, botID string) (domain.SideChat, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return domain.SideChat{}, err
	}
	r, err := e.Store.SideOfBot(ctx, bot.ID)
	if err != nil {
		return domain.SideChat{}, err
	}
	return e.sideOut(r), nil
}

// AskSide asks a side question. A bot has one side chat at a time: while it
// is open, the question goes there.
func (e *Engine) AskSide(ctx context.Context, botID string, m MessageInput) (domain.SideChat, domain.Item, error) {
	var none domain.Item
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return domain.SideChat{}, none, err
	}
	if m.Empty() {
		return domain.SideChat{}, none, errors.New("the message is empty")
	}
	e.sideMu.Lock()
	r, err := e.Store.SideOfBot(ctx, bot.ID)
	if errors.Is(err, store.ErrNotFound) {
		r = store.SideRecord{SideChat: domain.SideChat{ID: domain.NewID(), BotID: bot.ID, ThreadID: domain.NewID(), CreatedAt: e.cfg.Now()}}
		if r.ChatSeq, err = e.Store.LastSeq(ctx, bot.ThreadID); err == nil {
			err = e.Store.CreateSide(ctx, r)
		}
	}
	e.sideMu.Unlock()
	if err != nil {
		return domain.SideChat{}, none, err
	}
	it, err := e.MessageSide(ctx, r.ID, m)
	return e.sideOut(r), it, err
}

// MessageSide writes into a side chat.
func (e *Engine) MessageSide(ctx context.Context, sideID string, m MessageInput) (domain.Item, error) {
	r, err := e.Store.Side(ctx, sideID)
	if err != nil {
		return domain.Item{}, err
	}
	if m.Empty() {
		return domain.Item{}, errors.New("the message is empty")
	}
	// An app that got no answer sends again: the message counts once.
	if it, ok := e.sentBefore(ctx, r.ThreadID, m.ClientID); ok {
		return it, nil
	}
	mentions, err := cleanMentions(m.Mentions)
	if err != nil {
		return domain.Item{}, err
	}
	in := domain.Bot{ThreadID: r.ThreadID}
	reply, err := e.replyRef(ctx, in, m.ReplyTo, m.ReplyQuote)
	if err != nil {
		return domain.Item{}, err
	}
	quotes, err := e.quoteRefs(ctx, in, m.Quotes)
	if err != nil {
		return domain.Item{}, err
	}
	it := domain.Item{ThreadID: r.ThreadID, Kind: domain.KindUserMessage, Author: threads.UserAuthor(), Status: domain.ItemQueued, Text: &m.Text,
		Data: domain.MustJSON(domain.UserMessageData{Attachments: domain.NonNil(m.Attachments), Voice: m.Voice, ClientID: domain.StrPtr(m.ClientID), Mentions: mentions,
			ReplyTo: reply, Quotes: quotes})}
	if err := e.Writer.Create(ctx, &it); err != nil {
		return it, err
	}
	e.actorFor(sideKey(r.BotID, r.ID)).enqueue(&input{kind: triggerUser, itemID: it.ID, seq: it.Seq, text: m.Text,
		attachments: m.Attachments, voice: m.Voice, mentions: mentions, replyTo: reply, quotes: quotes})
	return it, nil
}

// CancelSide stops the answer in a side chat.
func (e *Engine) CancelSide(botID, sideID string) bool {
	a := e.existingActor(sideKey(botID, sideID))
	return a != nil && a.cancelTurn()
}

// CloseSide ends a side chat and removes its thread.
func (e *Engine) CloseSide(ctx context.Context, sideID string) error {
	r, err := e.Store.Side(ctx, sideID)
	if err != nil {
		return err
	}
	e.stopSide(ctx, r.BotID, r.ID)
	if err := e.Store.DeleteSide(ctx, r.ID); err != nil {
		return err
	}
	e.publishSide(r.BotID, nil)
	return nil
}

func (e *Engine) stopSide(ctx context.Context, botID, sideID string) {
	key := sideKey(botID, sideID)
	e.mu.Lock()
	a := e.actors[key]
	delete(e.actors, key)
	e.mu.Unlock()
	if a != nil {
		a.stop()
	}
	if e.Approvals != nil {
		if r, err := e.Store.Side(ctx, sideID); err == nil {
			e.Approvals.CancelPendingInThread(ctx, r.ThreadID)
		}
	}
}

// MoveSide puts the questions and answers of a side chat into the bot's
// chat and closes it. The bot reads them with the user's next message. It
// returns the first item of the chat that came from it.
func (e *Engine) MoveSide(ctx context.Context, sideID string) (domain.Item, error) {
	var first domain.Item
	e.sideMu.Lock()
	defer e.sideMu.Unlock()
	r, err := e.Store.Side(ctx, sideID)
	if err != nil {
		return first, err
	}
	if a := e.existingActor(sideKey(r.BotID, r.ID)); a != nil && (a.currentTurnID() != "" || a.hasQueue()) {
		return first, ErrSideBusy
	}
	bot, err := e.Store.Bot(ctx, r.BotID)
	if err != nil {
		return first, err
	}
	items, err := e.Store.ItemsByKind(ctx, r.ThreadID, []string{domain.KindUserMessage, domain.KindAssistantMessage, domain.KindFiles}, 0, 200)
	if err != nil {
		return first, err
	}
	var note strings.Builder
	for _, it := range items {
		text := strings.TrimSpace(domain.Deref(it.Text))
		if it.Status == domain.ItemCancelled || text == "" && it.Kind == domain.KindAssistantMessage {
			continue
		}
		out := domain.Item{ThreadID: bot.ThreadID, Kind: it.Kind, Author: it.Author, Status: domain.ItemDone, Text: it.Text, Data: markSide(it.Data, r.ID)}
		if err := e.Writer.Create(ctx, &out); err != nil {
			return first, err
		}
		if first.ID == "" {
			first = out
		}
		_ = e.Store.MarkRead(ctx, bot.ThreadID, out.Seq) // the user read it already
		who := "You answered"
		if it.Kind == domain.KindUserMessage {
			who = "The user asked"
		}
		if text != "" {
			fmt.Fprintf(&note, "%s: %s\n", who, domain.Truncate(text, 1200))
		}
	}
	if note.Len() > 0 {
		e.sideMarksToChat(ctx, bot.ID, r.ID)
		e.TellLater(ctx, bot.ID, "The user moved a side talk with you into this chat. "+strings.TrimSpace(note.String()))
	}
	e.stopSide(ctx, r.BotID, r.ID)
	if err := e.Store.DeleteSide(ctx, r.ID); err != nil {
		return first, err
	}
	e.publishSide(r.BotID, nil)
	return first, nil
}

// markSide adds the id of the side chat an item came from to its data.
func markSide(data json.RawMessage, id string) json.RawMessage {
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(data, &m)
	delete(m, "clientId")
	m["side"] = domain.MustJSON(id)
	return domain.MustJSON(m)
}

func (e *Engine) publishSide(botID string, s *domain.SideChat) {
	e.Bus.Publish(events.TypeSideUpdated, map[string]any{"botId": botID, "side": s})
}

// sideChanged tells clients how a side chat stands.
func (a *actor) sideChanged() {
	r, err := a.e.Store.Side(context.WithoutCancel(a.ctx), a.side)
	if err != nil {
		return
	}
	s := a.e.sideOut(r)
	a.e.publishSide(r.BotID, &s)
}

// --- its session ---

// sideConfig makes a session config that of a side chat.
func (e *Engine) sideConfig(cfg *runtime.SessionConfig, sideID string) {
	if sideID == "" {
		return
	}
	cfg.Env[sideIDEnv] = sideID
	for i := range cfg.MCPServers {
		h := map[string]string{tools.SideHeader: sideID}
		for k, v := range cfg.MCPServers[i].Headers {
			h[k] = v
		}
		cfg.MCPServers[i].Headers = h
	}
	if tools.IsFront(sideID) {
		return // see chatConfig
	}
	cfg.SystemPrompt += `
## This session

The user asks you something on the side, next to your chat. You start with what the chat holds, and the chat goes on without you: it may be working right now, in the same home folder. So answer the question and leave the work to the chat:

- Do not take the chat's task over, do not go on with it, and do not change files, send messages or start tasks, unless the user asks for exactly that here.
- Reading, searching and looking things up is fine.
- Keep the answer short. What you say here does not reach the chat, unless the user moves it there.
`
}

// sideHandoff is what a side chat starts with: the chat as it is now, what
// the chat is working on, and what was said in the side chat before.
func (e *Engine) sideHandoff(ctx context.Context, bot domain.Bot, sideID string, beforeSeq int64) *runtime.Handoff {
	chat, err := e.Store.Bot(ctx, bot.ID)
	if err != nil {
		return nil
	}
	h := e.buildHandoff(ctx, chat, 0)
	if h == nil {
		h = &runtime.Handoff{}
	}
	if a := e.existingActor(bot.ID); a != nil {
		if line := e.chatWork(ctx, chat, a); line != "" {
			h.Recent = append(h.Recent, runtime.HandoffTurn{Role: "system", Author: "Acorn", Text: line})
		}
	}
	items, err := e.itemsSeen(ctx, bot.ID, bot.ThreadID, handoffKinds, beforeSeq, e.cfg.RecentMessages)
	if err == nil && len(items) > 0 {
		h.Recent = append(h.Recent, runtime.HandoffTurn{Role: "system", Author: "Acorn", Text: "The side talk starts here:"})
		for _, it := range items {
			if it.Status == domain.ItemQueued || it.Status == domain.ItemCancelled {
				continue
			}
			if t, ok := handoffTurn(bot, it); ok {
				h.Recent = append(h.Recent, t)
			}
		}
	}
	if h.Summary == "" && len(h.Recent) == 0 {
		return nil
	}
	return h
}

// chatWork says what the chat works on now.
func (e *Engine) chatWork(ctx context.Context, chat domain.Bot, a *actor) string {
	turn := a.currentTurnID()
	if turn == "" {
		return ""
	}
	items, err := e.Store.TurnItems(ctx, chat.ThreadID, turn)
	if err != nil {
		return ""
	}
	var steps []string
	for _, it := range items {
		if it.Kind == domain.KindToolCall {
			var d domain.ToolCallData
			_ = json.Unmarshal(it.Data, &d)
			steps = append(steps, domain.Truncate(oneLine(d.Title), 160)+" ("+d.Status+")")
		}
	}
	text := "Your chat is working on the last message right now."
	if n := len(steps); n > 0 {
		text += fmt.Sprintf(" It has taken %d steps; the latest: %s.", n, strings.Join(slices.Clone(steps[max(0, n-8):]), "; "))
	}
	return text
}
