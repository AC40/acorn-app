package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"acorn/internal/domain"
)

// MaxReactionsPerAuthor bounds the different emoji one author puts on an item.
const MaxReactionsPerAuthor = 8

// ErrTooManyReactions is returned when an author has too many reactions on an item.
var ErrTooManyReactions = errors.New("too many reactions on this message")

// ReactionChange is one add or remove.
type ReactionChange struct {
	ItemID string
	Emoji  string
	Author domain.Author
	Add    bool
	// Replace removes the author's other reactions on the item first (a
	// bot has one reaction per message, which it can change).
	Replace bool
	At      time.Time
}

func sameAuthor(a, b domain.Author) bool {
	return a.Type == b.Type && domain.Deref(a.ID) == domain.Deref(b.ID)
}

// ChangeReaction adds or removes a reaction and returns the item. changed
// is false when nothing had to change (adding one that is there, removing
// one that is not).
func (s *Store) ChangeReaction(ctx context.Context, c ReactionChange) (it domain.Item, changed bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		it, err = scanItem(tx.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE id = ?`, c.ItemID))
		if err != nil {
			return err
		}
		var out []domain.Reaction
		has, own := false, 0
		for _, r := range it.Reactions {
			mine := sameAuthor(r.Author, c.Author)
			if mine && r.Emoji == c.Emoji {
				has = true
				if !c.Add {
					changed = true
					continue
				}
			} else if mine && c.Add && c.Replace {
				changed = true
				continue
			}
			if mine {
				own++
			}
			out = append(out, r)
		}
		if c.Add && !has {
			if own >= MaxReactionsPerAuthor {
				return ErrTooManyReactions
			}
			at := c.At
			if at.IsZero() {
				at = domain.Now()
			}
			out = append(out, domain.Reaction{Emoji: c.Emoji, Author: c.Author, CreatedAt: at})
			changed = true
		}
		if !changed {
			return nil
		}
		it.Reactions = out
		var userAt *time.Time
		for _, r := range out {
			if r.Author.Type == domain.AuthorUser && (userAt == nil || r.CreatedAt.After(*userAt)) {
				userAt = &r.CreatedAt
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE items SET reactions = ?, reacted_at = ? WHERE id = ?`, jsonOrNull(out), msPtr(userAt), c.ItemID)
		return err
	})
	return it, changed, err
}

// ItemsReactedSince returns the items of a thread with a user reaction
// newer than since, oldest first.
func (s *Store) ItemsReactedSince(ctx context.Context, threadID string, since time.Time, limit int) ([]domain.Item, error) {
	if limit <= 0 {
		limit = 20
	}
	items, err := list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND reacted_at > ?
		ORDER BY seq DESC LIMIT ?`, threadID, ms(since), limit)
	slices.Reverse(items)
	return items, err
}
