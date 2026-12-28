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

type Service struct {
	store  *store.Store
	writer Writer
}

type Writer interface {
	Update(ctx context.Context, it *domain.Item) error
}

func New(s *store.Store, w Writer) *Service { return &Service{store: s, writer: w} }

var ErrEmpty = errors.New("memory content is empty")

const MaxContent = 4000

func checkKind(k domain.MemoryKind) error {
	switch k {
	case domain.MemoryCore, domain.MemoryFact, domain.MemoryEpisode:
		return nil
	}
	return domain.Invalid("kind must be core, fact or episode")
}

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

func (s *Service) Get(ctx context.Context, id string) (domain.Memory, error) {
	return s.store.Memory(ctx, id)
}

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

func (s *Service) List(ctx context.Context, botID, query string) ([]domain.Memory, error) {
	f := store.MemoryFilter{BotID: botID, IncludeShared: true}
	if strings.TrimSpace(query) != "" {
		f.Limit = 50
		return s.store.SearchMemories(ctx, query, f)
	}
	return s.store.Memories(ctx, f)
}
