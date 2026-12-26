// Package memory is the memory service over the store. Core memories (and
// pinned ones) go into every system prompt as long as they fit (reach.go);
// the rest is searched on demand.
package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// Service manages memories.
type Service struct {
	store  *store.Store
	writer Writer
}

// Writer changes the items of a chat and tells the apps (threads.Writer).
type Writer interface {
	Update(ctx context.Context, it *domain.Item) error
}

// New returns a service.
func New(s *store.Store, w Writer) *Service { return &Service{store: s, writer: w} }

// ErrEmpty is returned for empty content.
var ErrEmpty = errors.New("memory content is empty")

// MaxContent is the longest memory accepted.
const MaxContent = 4000

func checkKind(k domain.MemoryKind) error {
	switch k {
	case domain.MemoryCore, domain.MemoryFact, domain.MemoryEpisode:
		return nil
	}
	return domain.Invalid("kind must be core, fact or episode")
}

// checkContent returns the text as it is stored.
func checkContent(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ErrEmpty
	}
	if n := utf8.RuneCountInString(text); n > MaxContent {
		return "", domain.Invalid(fmt.Sprintf("memory is too long (%d characters, max %d)", n, MaxContent))
	}
	return text, nil
}

// Save stores a new memory. botID "" makes it shared by all bots.
func (s *Service) Save(ctx context.Context, botID string, kind domain.MemoryKind, content string, source domain.MemorySource) (domain.Memory, error) {
	m, err := s.save(ctx, domain.Memory{BotID: domain.StrPtr(botID), Kind: kind, Content: content, Source: source})
	if err == nil && source == domain.SourceUser {
		err = s.userChanged(ctx, domain.Memory{}, m)
	}
	return m, err
}

func (s *Service) save(ctx context.Context, m domain.Memory) (domain.Memory, error) {
	m, err := fresh(m)
	if err != nil {
		return m, err
	}
	return m, s.store.CreateMemory(ctx, m)
}

// fresh checks a new memory and gives it its id and time.
func fresh(m domain.Memory) (domain.Memory, error) {
	var err error
	if m.Content, err = checkContent(m.Content); err != nil {
		return domain.Memory{}, err
	}
	if m.Kind == "" {
		m.Kind = domain.MemoryFact
	}
	if err := checkKind(m.Kind); err != nil {
		return domain.Memory{}, err
	}
	m.ID, m.CreatedAt = domain.NewID(), domain.Now()
	m.UpdatedAt = m.CreatedAt
	return m, nil
}

// Get returns one memory.
func (s *Service) Get(ctx context.Context, id string) (domain.Memory, error) {
	return s.store.Memory(ctx, id)
}

// Update changes content and/or pinned, for the user: a text they edited is
// their own word from then on.
func (s *Service) Update(ctx context.Context, id string, content *string, pinned *bool, kind *domain.MemoryKind) (domain.Memory, error) {
	m, err := s.store.Memory(ctx, id)
	if err != nil {
		return m, err
	}
	before := m
	var gone []string
	if content != nil {
		if m, gone, err = s.settle(ctx, m, *content, true); err != nil {
			return m, err
		}
	}
	if pinned != nil {
		m.Pinned = *pinned
	}
	if kind != nil {
		if err := checkKind(*kind); err != nil {
			return m, err
		}
		m.Kind = *kind
	}
	if err := s.store.UpdateMemory(ctx, m, gone...); err != nil {
		return m, err
	}
	return m, s.userChanged(ctx, before, m)
}

// List returns a bot's memories plus shared ones; with query it searches.
func (s *Service) List(ctx context.Context, botID, query string) ([]domain.Memory, error) {
	f := store.MemoryFilter{BotID: botID, IncludeShared: true}
	if strings.TrimSpace(query) != "" {
		f.Limit = 50
		return s.store.SearchMemories(ctx, query, f)
	}
	return s.store.Memories(ctx, f)
}
