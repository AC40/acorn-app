// Package threads writes thread items: it stores them and publishes the
// matching item.* events. Every package that adds to a thread uses it.
package threads

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// Writer stores items and publishes events.
type Writer struct {
	store *store.Store
	bus   events.Publisher
}

// New returns a writer.
func New(s *store.Store, bus events.Publisher) *Writer { return &Writer{store: s, bus: bus} }

// Create appends it to its thread (assigning ID and Seq) and publishes
// item.created.
func (w *Writer) Create(ctx context.Context, it *domain.Item) error {
	if err := w.store.CreateItem(ctx, it); err != nil {
		return err
	}
	w.bus.Publish(events.TypeItemCreated, it)
	w.touch(ctx, it)
	return nil
}

// CreateOnce is Create for a user message with the sending app's own id:
// when the thread already has a message with that id, nothing is added, it
// becomes that message and repeat is true. An empty clientID always creates.
func (w *Writer) CreateOnce(ctx context.Context, it *domain.Item, clientID string) (repeat bool, err error) {
	if clientID == "" {
		return false, w.Create(ctx, it)
	}
	if repeat, err = w.store.CreateMessage(ctx, it, clientID); err != nil || repeat {
		return repeat, err
	}
	w.bus.Publish(events.TypeItemCreated, it)
	w.touch(ctx, it)
	return false, nil
}

// IsNews reports whether an item is something the user wants to see at the
// top of the bot list: a message, a request for approval or an error. The
// steps of a turn (tool calls, routine markers, summaries) and the answer of
// a routine run that found nothing (data.quiet) are not news, so a routine
// that runs every hour does not keep its bot at the top.
func IsNews(it *domain.Item) bool {
	switch it.Kind {
	case domain.KindUserMessage, domain.KindBotMessage, domain.KindApproval, domain.KindError, domain.KindFiles,
		domain.KindSignIn, domain.KindRoutineSuggestion, domain.KindMeeting:
		return true
	case domain.KindAssistantMessage, domain.KindRoutineNotice:
		return !strings.Contains(string(it.Data), `"quiet":true`)
	}
	return false
}

// touch moves the bot (or group) of a news item to the top of the list.
func (w *Writer) touch(ctx context.Context, it *domain.Item) {
	if !IsNews(it) {
		return
	}
	if b, err := w.store.BotByThread(ctx, it.ThreadID); err == nil {
		_ = w.store.TouchBotActivity(ctx, b.ID, it.CreatedAt)
	} else if g, err := w.store.GroupByThread(ctx, it.ThreadID); err == nil {
		_ = w.store.TouchGroupActivity(ctx, g.ID, it.CreatedAt)
	}
}

// Promote stores an item that became news after it was created (the answer
// of a quiet routine run that did find something) and counts it as activity.
func (w *Writer) Promote(ctx context.Context, it *domain.Item) error {
	if err := w.Update(ctx, it); err != nil {
		return err
	}
	w.touch(ctx, it)
	return nil
}

// Update stores it and publishes item.updated with the full snapshot.
func (w *Writer) Update(ctx context.Context, it *domain.Item) error {
	it.UpdatedAt = domain.Now()
	if err := w.store.SaveItem(ctx, it); err != nil {
		return err
	}
	w.bus.Publish(events.TypeItemUpdated, it)
	return nil
}

// ErrBadEmoji is returned for a reaction that is not one emoji.
var ErrBadEmoji = errors.New("a reaction must be one emoji")

// ValidEmoji reports whether s looks like one emoji (or one emoji
// sequence): no letters, spaces or punctuation of a text, at most 64 bytes.
func ValidEmoji(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	wide := false
	for _, r := range s {
		switch {
		case r < 0x80:
			// keycaps: 1️⃣ #️⃣ *️⃣
			if !(r >= '0' && r <= '9' || r == '#' || r == '*') {
				return false
			}
		case unicode.IsLetter(r) && !unicode.Is(unicode.Regional_Indicator, r), unicode.IsSpace(r), unicode.IsControl(r):
			return false
		default:
			wide = true
		}
	}
	return wide
}

// Reactable reports whether items of a kind can get reactions: messages
// and routine prompts.
func Reactable(kind string) bool {
	switch kind {
	case domain.KindUserMessage, domain.KindAssistantMessage, domain.KindBotMessage, domain.KindRoutineRun:
		return true
	}
	return false
}

// ErrNotReactable is returned for a reaction on an item that is not a message.
var ErrNotReactable = errors.New("only messages can get reactions")

// React adds (add) or removes the author's emoji on an item and publishes
// item.updated when that changed something. With replace, the author's
// other reactions on the item go (bots keep one reaction per message).
func (w *Writer) React(ctx context.Context, itemID string, author domain.Author, emoji string, add, replace bool) (domain.Item, error) {
	emoji = strings.TrimSpace(emoji)
	if !ValidEmoji(emoji) {
		return domain.Item{}, ErrBadEmoji
	}
	cur, err := w.store.Item(ctx, itemID)
	if err != nil {
		return cur, err
	}
	if !Reactable(cur.Kind) {
		return cur, ErrNotReactable
	}
	it, changed, err := w.store.ChangeReaction(ctx, store.ReactionChange{ItemID: itemID, Emoji: emoji, Author: author,
		Add: add, Replace: replace, At: domain.Now()})
	if err != nil {
		return it, err
	}
	if changed {
		w.bus.Publish(events.TypeItemUpdated, &it)
	}
	return it, nil
}

// Delta publishes a text delta (the caller stores the full text later).
func (w *Writer) Delta(it *domain.Item, delta string) {
	w.bus.Publish(events.TypeItemDelta, map[string]any{
		"itemId": it.ID, "threadId": it.ThreadID, "seq": it.Seq, "textDelta": delta,
	})
}

// Authors.

// UserAuthor is the person using the clients.
func UserAuthor() domain.Author { return domain.Author{Type: domain.AuthorUser} }

// BotAuthor is a bot.
func BotAuthor(b domain.Bot) domain.Author {
	return domain.Author{Type: domain.AuthorBot, ID: domain.Ptr(b.ID), Name: domain.Ptr(b.Name)}
}

// SystemAuthor is Acorn itself.
func SystemAuthor() domain.Author {
	return domain.Author{Type: domain.AuthorSystem, Name: domain.Ptr("Acorn")}
}

// RoutineAuthor is a routine.
func RoutineAuthor(id, name string) domain.Author {
	return domain.Author{Type: domain.AuthorRoutine, ID: domain.Ptr(id), Name: domain.Ptr(name)}
}
