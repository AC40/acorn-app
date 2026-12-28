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

type Writer struct {
	store *store.Store
	bus   events.Publisher
}

func New(s *store.Store, bus events.Publisher) *Writer { return &Writer{store: s, bus: bus} }

func (w *Writer) Create(ctx context.Context, it *domain.Item) error {
	if err := w.store.CreateItem(ctx, it); err != nil {
		return err
	}
	w.bus.Publish(events.TypeItemCreated, it)
	w.touch(ctx, it)
	return nil
}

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

func IsNews(it *domain.Item) bool {
	switch it.Kind {
	case domain.KindUserMessage, domain.KindBotMessage, domain.KindApproval, domain.KindError, domain.KindFiles,
		domain.KindSignIn, domain.KindRoutineSuggestion, domain.KindMeeting:
		return true
	case domain.KindAssistantMessage, domain.KindRoutineNotice:
		return !it.Quiet()
	}
	return false
}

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

func (w *Writer) Promote(ctx context.Context, it *domain.Item) error {
	if err := w.Update(ctx, it); err != nil {
		return err
	}
	w.touch(ctx, it)
	return nil
}

func (w *Writer) Update(ctx context.Context, it *domain.Item) error {
	it.UpdatedAt = domain.Now()
	if err := w.store.SaveItem(ctx, it); err != nil {
		return err
	}
	w.bus.Publish(events.TypeItemUpdated, it)
	return nil
}

var ErrBadEmoji = errors.New("a reaction must be one emoji")

func ValidEmoji(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	wide := false
	for _, r := range s {
		switch {
		case r < 0x80:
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

func Reactable(kind domain.ItemKind) bool {
	switch kind {
	case domain.KindUserMessage, domain.KindAssistantMessage, domain.KindBotMessage, domain.KindRoutineRun:
		return true
	}
	return false
}

var ErrNotReactable = errors.New("only messages can get reactions")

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

func (w *Writer) Delta(it *domain.Item, delta string) {
	w.bus.Publish(events.TypeItemDelta, map[string]any{
		"itemId": it.ID, "threadId": it.ThreadID, "seq": it.Seq, "textDelta": delta,
	})
}

func UserAuthor() domain.Author { return domain.Author{Type: domain.AuthorUser} }

func BotAuthor(b domain.Bot) domain.Author {
	return domain.Author{Type: domain.AuthorBot, ID: domain.Ptr(b.ID), Name: domain.Ptr(b.Name)}
}

func SystemAuthor() domain.Author {
	return domain.Author{Type: domain.AuthorSystem, Name: domain.Ptr("Acorn")}
}

func RoutineAuthor(id, name string) domain.Author {
	return domain.Author{Type: domain.AuthorRoutine, ID: domain.Ptr(id), Name: domain.Ptr(name)}
}
