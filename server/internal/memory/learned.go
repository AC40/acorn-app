package memory

import (
	"context"
	"errors"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// Learned is one thing that a bot has learned lately, for the user to look
// over: where it is from, what it replaces, and when.
type Learned struct {
	domain.Memory
	Change string `json:"change"` // "new" or "changed"
	// Instead is the older memory that a report stands next to.
	Instead *domain.Memory `json:"instead,omitempty"`
}

// Learned lists what changed since a time, the newest first. botID "" means
// all bots. What the user wrote into the memory themselves is not news.
func (s *Service) Learned(ctx context.Context, botID string, since time.Time, limit int) ([]Learned, error) {
	list, err := s.store.MemoriesSince(ctx, botID, since, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Learned, 0, len(list))
	for _, m := range list {
		l := Learned{Memory: m, Change: "new"}
		if m.CreatedAt.Before(since) || m.Past != "" {
			l.Change = "changed"
		}
		if m.Over != "" {
			if old, err := s.store.Memory(ctx, m.Over); err == nil {
				l.Instead = &old
				l.Change = "changed"
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// settle is a correction by the user, in the app (byHand) or through the bot:
// their word replaces the reports about a memory, and a report that they put
// right takes the place of the older memory it was about. It returns the
// memory without the new content, and what has to go.
func (s *Service) settle(ctx context.Context, m domain.Memory, content string, byHand bool) (domain.Memory, []domain.Memory, error) {
	gone, err := s.store.MemoriesOver(ctx, []string{m.ID})
	if err != nil {
		return m, nil, err
	}
	now := domain.Now()
	past := ""
	keep := func(old domain.Memory, until time.Time) {
		if loses(old.Content, content) && !strings.Contains(old.Content, Gone) {
			past = joinPast(past, addPast("", old, until))
		}
		past = joinPast(past, old.Past)
	}
	first := now
	for _, r := range gone {
		keep(r, now)
		first = r.CreatedAt
	}
	switch {
	case len(gone) > 0:
		keep(m, first)
	case byHand && !loses(content, m.Content): // only taken out: they want it gone
		past = m.Past
	default:
		past = outlived(m, content, now)
	}
	if m.Over != "" {
		if old, err := s.store.Memory(ctx, m.Over); err == nil {
			keep(old, m.CreatedAt)
			gone = append(gone, old)
			m.Pinned = m.Pinned || old.Pinned
			if old.Kind == domain.MemoryCore {
				m.Kind = old.Kind
			}
		}
	}
	if !byHand {
		m.Source = domain.SourceBot
	} else if m.Source == domain.SourceOutside {
		m.Source = domain.SourceUser
	}
	m.SaidBy = ""
	m.Over, m.Past = "", past
	return m, gone, nil
}
