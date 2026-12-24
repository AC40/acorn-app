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
	BotID, Kind, Content string // BotID "" = shared by all bots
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
		if m, err = s.change(ctx, m, &content, m.Past, nil, nil); err != nil {
			return m, err
		}
		return m, s.drop(ctx, gone)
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
	past := outlived(m, content, domain.Now())
	m.SaidBy = who(by)
	return s.change(ctx, m, &content, past, nil, nil)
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
	if err := s.Delete(ctx, id); err != nil {
		return err
	}
	return s.drop(ctx, reports)
}

func (s *Service) drop(ctx context.Context, list []domain.Memory) error {
	for _, m := range list {
		if err := s.Delete(ctx, m.ID); err != nil {
			return err
		}
	}
	return nil
}

// WithReports adds the newer reports about the memories of a list.
func (s *Service) WithReports(ctx context.Context, list []domain.Memory) []domain.Memory {
	have := map[string]bool{}
	ids := make([]string, 0, len(list))
	for _, m := range list {
		have[m.ID] = true
		ids = append(ids, m.ID)
	}
	more, err := s.store.MemoriesOver(ctx, ids)
	if err != nil {
		return list
	}
	for _, m := range more {
		if !have[m.ID] {
			list = append(list, m)
		}
	}
	return list
}

func who(by string) string {
	return domain.Truncate(strings.Join(strings.Fields(strings.NewReplacer("[", "(", "]", ")").Replace(by)), " "), 120)
}
