// Package memory is the memory service over the store. Core memories (and
// pinned ones) go into every system prompt as long as they fit (reach.go);
// the rest is searched on demand.
package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// Service manages memories.
type Service struct {
	store *store.Store
	// Changed hears of an item whose text ForgetEverywhere has changed.
	Changed func(ctx context.Context, it domain.Item)
}

// New returns a service.
func New(s *store.Store) *Service { return &Service{store: s} }

// ErrEmpty is returned for empty content.
var ErrEmpty = errors.New("memory content is empty")

// MaxContent is the longest memory accepted.
const MaxContent = 4000

func validKind(k string) bool {
	return k == domain.MemoryCore || k == domain.MemoryFact || k == domain.MemoryEpisode
}

// Save stores a new memory. botID "" makes it shared by all bots.
func (s *Service) Save(ctx context.Context, botID, kind, content, source string) (domain.Memory, error) {
	return s.save(ctx, domain.Memory{BotID: domain.StrPtr(botID), Kind: kind, Content: content, Source: source})
}

func (s *Service) save(ctx context.Context, m domain.Memory) (domain.Memory, error) {
	m.Content = strings.TrimSpace(m.Content)
	if m.Content == "" {
		return domain.Memory{}, ErrEmpty
	}
	if n := len([]rune(m.Content)); n > MaxContent {
		return domain.Memory{}, fmt.Errorf("memory is too long (%d characters, max %d)", n, MaxContent)
	}
	if m.Kind == "" {
		m.Kind = domain.MemoryFact
	}
	if !validKind(m.Kind) {
		return domain.Memory{}, fmt.Errorf("kind must be core, fact or episode")
	}
	m.ID, m.CreatedAt = domain.NewID(), domain.Now()
	m.UpdatedAt = m.CreatedAt
	return m, s.store.CreateMemory(ctx, m)
}

// Get returns one memory.
func (s *Service) Get(ctx context.Context, id string) (domain.Memory, error) {
	return s.store.Memory(ctx, id)
}

// Update changes content and/or pinned, for the user: a text they edited is
// their own word from then on.
func (s *Service) Update(ctx context.Context, id string, content *string, pinned *bool, kind *string) (domain.Memory, error) {
	m, err := s.store.Memory(ctx, id)
	if err != nil {
		return m, err
	}
	if content == nil {
		return s.change(ctx, m, nil, m.Past, pinned, kind)
	}
	m, gone, err := s.settle(ctx, m, *content, true)
	if err != nil {
		return m, err
	}
	if m, err = s.change(ctx, m, content, m.Past, pinned, kind); err != nil {
		return m, err
	}
	return m, s.drop(ctx, gone)
}

func (s *Service) change(ctx context.Context, m domain.Memory, content *string, past string, pinned *bool, kind *string) (domain.Memory, error) {
	if content != nil {
		c := strings.TrimSpace(*content)
		if c == "" {
			return m, ErrEmpty
		}
		if n := len([]rune(c)); n > MaxContent {
			return m, fmt.Errorf("memory is too long (%d characters, max %d)", n, MaxContent)
		}
		m.Content, m.Past, m.UpdatedAt = c, past, domain.Now()
	}
	if pinned != nil {
		m.Pinned = *pinned
	}
	if kind != nil {
		if !validKind(*kind) {
			return m, fmt.Errorf("kind must be core, fact or episode")
		}
		m.Kind = *kind
	}
	return m, s.store.UpdateMemory(ctx, m)
}

// Delete removes a memory.
func (s *Service) Delete(ctx context.Context, id string) error { return s.store.DeleteMemory(ctx, id) }

// List returns a bot's memories plus shared ones; with query it searches.
func (s *Service) List(ctx context.Context, botID, query string) ([]domain.Memory, error) {
	f := store.MemoryFilter{BotID: botID, IncludeShared: true}
	if strings.TrimSpace(query) != "" {
		f.Limit = 50
		return s.store.SearchMemories(ctx, query, f)
	}
	return s.store.Memories(ctx, f)
}
