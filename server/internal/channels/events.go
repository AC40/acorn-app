package channels

import (
	"context"
	"encoding/json"
	"html"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
)

// follow reads bus events and sends what must leave Acorn through the
// channels. A dropped subscription (too slow) is opened again.
func (s *Service) follow(ctx context.Context) {
	for ctx.Err() == nil {
		sub, _, _, _ := s.Bus.Subscribe(0, 4096)
		func() {
			defer sub.Close()
			for {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-sub.C:
					if !ok {
						return
					}
					s.handleEvent(ctx, ev)
				}
			}
		}()
		if ctx.Err() == nil {
			s.Log.Warn("channels: event stream dropped; following again")
			time.Sleep(200 * time.Millisecond)
		}
	}
}

type turnEvent struct {
	ThreadID    string `json:"threadId"`
	BotID       string `json:"botId"`
	TurnID      string `json:"turnId"`
	Trigger     string `json:"trigger"`
	Status      string `json:"status"`
	InputItemID string `json:"inputItemId"`
}

const botGone = "The bot this channel delivered to was deleted. Pick another bot."

func (s *Service) isBotGone(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.status[id].Message
	return m != nil && *m == botGone
}

func (s *Service) handleEvent(ctx context.Context, ev events.Event) {
	defer func() {
		if v := recover(); v != nil {
			s.Log.Error("channels: event handler panicked", "type", ev.Type, "panic", v)
		}
	}()
	switch ev.Type {
	case events.TypeTurnStarted:
		var t turnEvent
		if json.Unmarshal(ev.Data, &t) == nil {
			s.turnStarted(ctx, t)
		}
	case events.TypeTurnCompleted:
		var t turnEvent
		if json.Unmarshal(ev.Data, &t) == nil {
			// Sending can take a while; keep the event stream moving.
			go s.turnCompleted(context.WithoutCancel(ctx), t)
		}
	case events.TypeApprovalRequest:
		var r domain.ApprovalRequest
		if json.Unmarshal(ev.Data, &r) == nil {
			go s.approvalRequested(context.WithoutCancel(ctx), r)
		}
	case events.TypeApprovalResolved:
		var r domain.ApprovalRequest
		if json.Unmarshal(ev.Data, &r) == nil {
			go s.finishCards(context.WithoutCancel(ctx), r)
		}
	case events.TypeNotification:
		var n domain.Notification
		if json.Unmarshal(ev.Data, &n) == nil {
			go s.notification(context.WithoutCancel(ctx), n)
		}
	case events.TypeBotDeleted:
		var d struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			for _, r := range s.all() {
				if r.BotID == d.ID {
					s.setStatus(r.ID, StateError, botGone)
				}
			}
		}
	case events.TypeBotUpdated:
		// A restored bot gets its channels back.
		var d struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			for _, r := range s.all() {
				if r.BotID == d.ID && s.isBotGone(r.ID) {
					s.restart(r.ID)
				}
			}
		}
	}
}

// sourceOf returns the channel source of a thread item ("" kind if none).
func (s *Service) sourceOf(ctx context.Context, itemID string) (domain.Item, *domain.MessageSource) {
	if itemID == "" {
		return domain.Item{}, nil
	}
	it, err := s.Store.Item(ctx, itemID)
	if err == nil && it.Kind == domain.KindTaskResults {
		// The bot answers a message of the channel after background tasks.
		var d domain.TaskResultsData
		_ = json.Unmarshal(it.Data, &d)
		return it, d.Source
	}
	if err != nil || it.Kind != domain.KindUserMessage {
		return it, nil
	}
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	return it, d.Source
}

func (s *Service) turnStarted(ctx context.Context, t turnEvent) {
	chans := s.tgChannelsFor(t.BotID)
	if len(chans) == 0 {
		return
	}
	if _, err := s.Store.TaskByThread(ctx, t.ThreadID); err == nil {
		return // a background task: the bot reports what came out
	}
	it, src := s.sourceOf(ctx, t.InputItemID)
	for _, r := range chans {
		origin := src != nil && src.Kind == domain.SourceTelegram && src.ChannelID == r.ID
		if !origin && !r.Telegram.MirrorAll {
			continue
		}
		chats := r.Telegram.chatIDs()
		if origin {
			if id, err := strconv.ParseInt(src.Ref, 10, 64); err == nil {
				chats = []int64{id}
			}
		}
		if len(chats) == 0 {
			continue
		}
		c, err := s.tgClientFor(ctx, r)
		if err != nil {
			continue
		}
		if !origin {
			// Mirror: show what started the turn.
			var head string
			switch {
			case t.Trigger == "user" && it.ID != "":
				who := "You in Acorn"
				if src != nil {
					who = "Via " + src.Kind
					if src.Kind == domain.SourceEmail {
						who = "Email from " + src.From + " — " + src.Subject
					}
				}
				head = "<b>" + html.EscapeString(who) + ":</b>\n" + html.EscapeString(domain.Truncate(domain.Deref(it.Text), 3500))
			case t.Trigger == "routine" && it.ID != "":
				head = "<i>Routine: " + html.EscapeString(domain.Deref(it.Author.Name)) + "</i>"
			}
			if head != "" {
				go func(c *tgClient, chats []int64) {
					for _, ch := range chats {
						_, _ = c.sendMessage(ctx, ch, head, true, nil, 0)
					}
				}(c, chats)
			}
		}
		tctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		turn := &tgTurn{channelID: r.ID, chats: chats, origin: origin, stop: cancel}
		s.tg.mu.Lock()
		s.tg.turns[t.TurnID] = append(s.tg.turns[t.TurnID], turn)
		s.tg.mu.Unlock()
		if origin {
			go s.tgTypingLoop(tctx, c, chats)
		} else {
			cancel()
		}
	}
}

func (s *Service) turnCompleted(ctx context.Context, t turnEvent) {
	s.tg.mu.Lock()
	turns := s.tg.turns[t.TurnID]
	delete(s.tg.turns, t.TurnID)
	s.tg.mu.Unlock()
	if len(turns) == 0 {
		return
	}
	for _, tt := range turns {
		tt.stop()
	}
	text, quiet := s.finalAnswer(ctx, t)
	for _, tt := range turns {
		r, ok := s.get(tt.channelID)
		if !ok || !r.Enabled {
			continue
		}
		c, err := s.tgClientFor(ctx, r)
		if err != nil {
			continue
		}
		out := text
		switch {
		case t.Status == "cancelled" && tt.origin:
			out = "Stopped."
			if text != "" {
				out = text + "\n\n_Stopped._"
			}
		case t.Status == "error" && tt.origin:
			out = "The turn failed."
			if msg := s.turnError(ctx, t); msg != "" {
				out = "The turn failed: " + msg
			}
		case quiet && !tt.origin:
			out = "" // a routine run that found nothing
		}
		if strings.TrimSpace(out) == "" {
			continue
		}
		for _, ch := range tt.chats {
			if err := s.sendTG(ctx, c, ch, out); err != nil {
				s.Log.Warn("channels: answer not sent to Telegram", "channel", r.ID, "err", err)
			}
		}
		if tt.origin {
			s.touched(ctx, r.ID)
		}
	}
}

// finalAnswer is the text of the last assistant message of a turn.
func (s *Service) finalAnswer(ctx context.Context, t turnEvent) (text string, quiet bool) {
	items, err := s.Store.TurnItems(ctx, t.ThreadID, t.TurnID)
	if err != nil {
		return "", false
	}
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Kind != domain.KindAssistantMessage || strings.TrimSpace(domain.Deref(it.Text)) == "" {
			continue
		}
		var d struct {
			Quiet bool `json:"quiet"`
		}
		_ = json.Unmarshal(it.Data, &d)
		return strings.TrimSpace(domain.Deref(it.Text)), d.Quiet
	}
	return "", t.Trigger == "routine"
}

func (s *Service) turnError(ctx context.Context, t turnEvent) string {
	items, err := s.Store.TurnItems(ctx, t.ThreadID, t.TurnID)
	if err != nil {
		return ""
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == domain.KindError {
			return domain.Deref(items[i].Text)
		}
	}
	return ""
}

// approvalRequested sends a card to the Telegram channels of the bot when
// the turn came from Telegram, or when the channel sends every approval.
func (s *Service) approvalRequested(ctx context.Context, ar domain.ApprovalRequest) {
	chans := s.tgChannelsFor(ar.BotID)
	var src *domain.MessageSource
	var task *domain.Task
	if t, err := s.Store.TaskByThread(ctx, ar.ThreadID); err == nil {
		// A background task belongs to its owner's chat, whoever does the work.
		task, src = &t, t.Origin.Source
		if t.OwnerID != ar.BotID {
			chans = append(s.tgChannelsFor(t.OwnerID), chans...)
		}
	} else if ar.TurnID != "" {
		if turn, err := s.Store.Turn(ctx, ar.TurnID); err == nil {
			_, src = s.sourceOf(ctx, turn.InputItemID)
		}
	}
	for _, r := range chans {
		origin := src != nil && src.Kind == domain.SourceTelegram && src.ChannelID == r.ID
		if !origin && !r.Telegram.SendApprovals {
			continue
		}
		s.sendApprovalCard(ctx, r, ar, task)
	}
}

// notification sends notify_user and routine notifications to Telegram.
func (s *Service) notification(ctx context.Context, n domain.Notification) {
	for _, r := range s.tgChannelsFor("") {
		t := r.Telegram
		// A note without a bot comes from Acorn itself (a full disk).
		if !t.SendNotifications || (n.BotID != "" && r.BotID != n.BotID && !t.NotifyAllBots) {
			continue
		}
		if t.MirrorAll && r.BotID == n.BotID && n.ItemID != nil {
			continue // a routine result; the mirrored answer already went out
		}
		c, err := s.tgClientFor(ctx, r)
		if err != nil {
			continue
		}
		md := "🔔 **" + strings.ReplaceAll(n.Title, "*", "") + "**"
		if n.BotID != "" && (r.BotID != n.BotID || t.NotifyAllBots) {
			md += " · " + s.botName(ctx, n.BotID)
		}
		if body := strings.TrimSpace(n.Body); body != "" {
			md += "\n\n" + body
		}
		for _, ch := range t.chatIDs() {
			if err := s.sendTG(ctx, c, ch, md); err != nil {
				s.Log.Warn("channels: notification not sent to Telegram", "channel", r.ID, "err", err)
			}
		}
	}
}
