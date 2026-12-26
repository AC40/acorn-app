package memory

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"acorn/internal/domain"
)

// Said is a statement to remember, with whose words it is.
type Said struct {
	BotID   string // "" = shared by all bots
	Kind    domain.MemoryKind
	Content string
	// By names the other people who said it ("" = the user, or the bot from
	// its own work).
	By string
}

// Tell stores a new memory.
func (s *Service) Tell(ctx context.Context, in Said) (domain.Memory, error) {
	if in.By == "" {
		return s.Save(ctx, in.BotID, in.Kind, in.Content, domain.SourceBot)
	}
	return s.save(ctx, domain.Memory{BotID: domain.StrPtr(in.BotID), Kind: in.Kind, Content: in.Content,
		Source: domain.SourceOutside, SaidBy: who(in.By)})
}

// Correct changes a memory. What other people say never replaces what the
// user or the bot itself stored: it goes next to it, as a newer report, once
// for each memory. The user's word replaces both. It returns the memory that
// holds the statement now.
func (s *Service) Correct(ctx context.Context, id, content, by string) (domain.Memory, error) {
	m, err := s.store.Memory(ctx, id)
	if err != nil {
		return m, err
	}
	if by == "" {
		m, gone, err := s.settle(ctx, m, content, false)
		if err != nil {
			return m, err
		}
		return m, s.store.UpdateMemory(ctx, m, gone...)
	}
	reports, err := s.store.MemoriesOver(ctx, []string{id})
	if err != nil {
		return m, err
	}
	if m.Source != domain.SourceOutside {
		content = newIn(content, m.Content)
		if len(reports) == 0 {
			return s.save(ctx, domain.Memory{BotID: m.BotID, Kind: m.Kind, Content: content, Source: domain.SourceOutside, SaidBy: who(by), Over: id})
		}
		m = reports[0]
	}
	if content, err = checkContent(content); err != nil {
		return m, err
	}
	now := domain.Now()
	m.Past = outlived(m, content, now)
	m.Content, m.SaidBy, m.UpdatedAt = content, who(by), now
	return m, s.store.UpdateMemory(ctx, m)
}

// newIn leaves of a report what the older memory does not say already. A bot
// likes to write the whole entry again with one thing changed; then all the
// old things in it would look new, and said by who only changed the one.
func newIn(report, old string) string {
	key := func(s string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), ".!?;")) }
	have := map[string]bool{}
	for _, s := range sentences(old) {
		have[key(s)] = true
	}
	var out []string
	for _, s := range sentences(report) {
		if !have[key(s)] {
			out = append(out, strings.TrimSpace(s))
		}
	}
	if len(out) == 0 {
		return report // the same again: they confirm it
	}
	return strings.Join(out, " ")
}

// sentenceEnd wants a word of three letters before the stop and a capital
// after it, so that "Dr. Weber" and "1. April" stay in one piece.
var (
	sentenceEnd = regexp.MustCompile(`(\p{L}{3,}|\))[.!?;]+\s+\p{Lu}|\n+`)
	shortForms  = regexp.MustCompile(`(?i)\b(prof|str|tel|bzw|usw|etc|mrs|inkl|ca|vgl|evtl|jan|feb|mar|apr|jun|jul|aug|sep|sept|okt|oct|nov|dez|dec)[.]\s+\p{Lu}$`)
)

func sentences(s string) []string {
	var out []string
	last := 0
	for _, m := range sentenceEnd.FindAllStringIndex(s, -1) {
		end := m[1]
		if s[end-1] != '\n' {
			if shortForms.MatchString(s[last:end]) {
				continue
			}
			_, n := utf8.DecodeLastRuneInString(s[:end])
			end -= n
		}
		out = append(out, s[last:end])
		last = end
	}
	return append(out, s[last:])
}

// Forget removes a memory and the reports about it.
func (s *Service) Forget(ctx context.Context, id string) error {
	reports, err := s.store.MemoriesOver(ctx, []string{id})
	if err != nil {
		return err
	}
	ids := make([]string, len(reports))
	for i, m := range reports {
		ids[i] = m.ID
	}
	return s.store.DeleteMemory(ctx, id, ids...)
}

// WithReports adds the newer reports about the memories of a list.
func (s *Service) WithReports(ctx context.Context, list []domain.Memory) ([]domain.Memory, error) {
	have := map[string]bool{}
	ids := make([]string, 0, len(list))
	for _, m := range list {
		have[m.ID] = true
		ids = append(ids, m.ID)
	}
	more, err := s.store.MemoriesOver(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, m := range more {
		if !have[m.ID] {
			list = append(list, m)
		}
	}
	return list, nil
}

func who(by string) string {
	return domain.Truncate(strings.Join(strings.Fields(strings.NewReplacer("[", "(", "]", ")").Replace(by)), " "), 120)
}
