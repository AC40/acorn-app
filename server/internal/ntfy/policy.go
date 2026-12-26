package ntfy

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

type kind int

const (
	kindApproval kind = iota
	kindQuestion
	kindSecret
	kindAnswer
	kindNote
	kindError
)

// news is one thing the user wants to hear about.
type news struct {
	kind kind
	// chat is the bot or the group it belongs to ("" for Acorn itself).
	chat string
	// who is "Clover", or "Clover in Family".
	who         string
	title, body string
	link        string // acorn://…
}

// private is what the message says when its words may not leave Acorn.
func (n news) private() string {
	switch n.kind {
	case kindApproval:
		return n.who + " needs your approval"
	case kindQuestion:
		return n.who + " asks you something"
	case kindSecret:
		return n.who + " needs a secret"
	case kindAnswer:
		return n.who + " answered"
	case kindNote:
		return n.who + " has news for you"
	}
	return n.who + " stopped with an error"
}

// policy decides which events are news. The rules are those of
// NotificationPolicy.swift; change both together.
type policy struct {
	turns []runningTurn // oldest first
	seen  []string      // told already
}

type runningTurn struct {
	id      string
	forUser bool // its answer is
}

const (
	maxTurns = 256
	maxSeen  = 500
	maxAge   = 2 * time.Minute // older news was missed, it is not new
)

type turnEvent struct {
	ThreadID    string             `json:"threadId"`
	BotID       string             `json:"botId"`
	TurnID      string             `json:"turnId"`
	Trigger     domain.TurnTrigger `json:"trigger"`
	Status      domain.TurnStatus  `json:"status"`
	InputItemID string             `json:"inputItemId"`
	ForUser     *bool              `json:"forUser"` // missing = true
}

func (p *policy) news(ctx context.Context, st *store.Store, ev events.Event) (news, bool) {
	switch ev.Type {
	case events.TypeTurnStarted:
		var t turnEvent
		if json.Unmarshal(ev.Data, &t) != nil {
			break
		}
		// A turn whose end was missed stays here until it is the oldest.
		if len(p.turns) >= maxTurns {
			p.turns = slices.Delete(p.turns, 0, 1)
		}
		p.turns = append(p.turns, runningTurn{t.TurnID, t.ForUser == nil || *t.ForUser})
	case events.TypeTurnCompleted:
		var t turnEvent
		if json.Unmarshal(ev.Data, &t) != nil {
			break
		}
		i := slices.IndexFunc(p.turns, func(r runningTurn) bool { return r.id == t.TurnID })
		if i < 0 {
			break
		}
		forUser := p.turns[i].forUser
		p.turns = slices.Delete(p.turns, i, i+1)
		if forUser {
			return answer(ctx, st, t)
		}
	case events.TypeApprovalRequest:
		var a domain.ApprovalRequest
		if json.Unmarshal(ev.Data, &a) == nil && a.State == domain.ApprovalPending && p.first("approval."+a.ID, a.CreatedAt) {
			return approval(ctx, st, a), true
		}
	case events.TypeNotification, events.TypeNotificationUpdated:
		var n domain.Notification
		if json.Unmarshal(ev.Data, &n) != nil || n.Read || n.SnoozedUntil != nil {
			break
		}
		key, at := "note."+n.ID, n.CreatedAt
		if n.ReturnedAt != nil { // a snooze is over: news once more
			key, at = key+n.ReturnedAt.String(), *n.ReturnedAt
		} else if ev.Type == events.TypeNotificationUpdated {
			break
		}
		if p.first(key, at) {
			return note(ctx, st, n), true
		}
	case events.TypeItemCreated:
		var it domain.Item
		if json.Unmarshal(ev.Data, &it) == nil && it.Kind == domain.KindError && p.first("error."+it.ID, it.CreatedAt) {
			return failure(ctx, st, it)
		}
	}
	return news{}, false
}

// first reports whether this is new, and remembers it.
func (p *policy) first(key string, at time.Time) bool {
	if time.Since(at) > maxAge {
		return false
	}
	if slices.Contains(p.seen, key) {
		return false
	}
	p.seen = append(p.seen, key)
	if len(p.seen) > maxSeen {
		p.seen = p.seen[len(p.seen)-maxSeen:]
	}
	return true
}

// place is the chat of a thread, and how a message calls the bot there.
func place(ctx context.Context, st *store.Store, threadID, botID string) (chat, who, link string) {
	who = "A bot"
	if b, err := st.Bot(ctx, botID); err == nil {
		who = b.Name
	}
	if g, err := st.GroupByThread(ctx, threadID); err == nil {
		return g.ID, who + " in " + g.Name, "acorn://group/" + g.ID
	}
	return botID, who, "acorn://bot/" + botID
}

func isTask(ctx context.Context, st *store.Store, threadID string) bool {
	_, err := st.TaskByThread(ctx, threadID)
	return err == nil
}

func answer(ctx context.Context, st *store.Store, t turnEvent) (news, bool) {
	// Routines report with notes, and work between bots is not the user's.
	if t.Trigger != domain.TurnByUser && t.Trigger != domain.TurnByGroup && t.Trigger != domain.TurnByTaskResults || t.Status == domain.TurnError || t.Status == domain.TurnCancelled || isTask(ctx, st, t.ThreadID) {
		return news{}, false
	}
	// A message that came through a channel is answered there.
	if it, err := st.Item(ctx, t.InputItemID); err == nil {
		var d struct {
			Source *domain.MessageSource `json:"source"`
		}
		if _ = json.Unmarshal(it.Data, &d); d.Source != nil && d.Source.Kind != domain.SourceEmail {
			return news{}, false
		}
	}
	items, err := st.TurnItems(ctx, t.ThreadID, t.TurnID)
	if err != nil {
		return news{}, false
	}
	text, link := "", ""
	chat, who, home := place(ctx, st, t.ThreadID, t.BotID)
	for _, it := range items {
		if it.Kind == domain.KindError {
			return news{}, false // the error is the news
		}
		var d struct {
			Quiet bool `json:"quiet"`
		}
		_ = json.Unmarshal(it.Data, &d)
		if v := strings.TrimSpace(domain.Deref(it.Text)); it.Kind == domain.KindAssistantMessage && v != "" && !d.Quiet {
			text, link = v, home+"?item="+it.ID
		}
	}
	return news{kind: kindAnswer, chat: chat, who: who, title: who, body: text, link: link}, text != ""
}

func approval(ctx context.Context, st *store.Store, a domain.ApprovalRequest) news {
	chat, who, _ := place(ctx, st, a.ThreadID, a.BotID)
	n := news{kind: kindApproval, chat: chat, who: who, title: who + " needs your OK", body: a.Title, link: "acorn://approval/" + a.ID}
	switch a.Kind {
	case approvals.KindQuestion:
		n.kind, n.title = kindQuestion, who+" asks you"
	case approvals.KindSecretRequest:
		n.kind, n.title = kindSecret, who+" needs a secret"
		if a.SecretRequest != nil {
			n.body = strings.TrimSpace(a.SecretRequest.Name + "\n" + a.Reason)
		}
	default:
		if p := strings.TrimSpace(domain.Deref(a.Preview)); p != "" && !strings.Contains(n.body, p) {
			n.body += "\n" + p
		}
	}
	return n
}

func note(ctx context.Context, st *store.Store, n domain.Notification) news {
	if n.BotID == "" { // from Acorn itself, a full disk
		return news{kind: kindNote, who: "Acorn", title: n.Title, body: n.Body, link: "acorn://inbox"}
	}
	_, who, link := place(ctx, st, "", n.BotID)
	if n.ItemID != nil {
		// The item may be in a group.
		if it, err := st.Item(ctx, *n.ItemID); err == nil {
			_, _, link = place(ctx, st, it.ThreadID, n.BotID)
		}
		link += "?item=" + *n.ItemID
	}
	title := who
	if n.Title != "" {
		title = n.Title + " · " + who
	}
	return news{kind: kindNote, chat: n.BotID, who: who, title: title, body: n.Body, link: link}
}

func failure(ctx context.Context, st *store.Store, it domain.Item) (news, bool) {
	if isTask(ctx, st, it.ThreadID) {
		return news{}, false
	}
	bot := domain.Deref(it.Author.ID)
	if b, err := st.BotByThread(ctx, it.ThreadID); err == nil {
		bot = b.ID
	} else if _, err := st.GroupByThread(ctx, it.ThreadID); err != nil {
		return news{}, false // a side question: it is on screen
	}
	chat, who, link := place(ctx, st, it.ThreadID, bot)
	return news{kind: kindError, chat: chat, who: who, title: who + " stopped with an error", body: domain.Deref(it.Text), link: link + "?item=" + it.ID}, true
}
