package chief

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
)

var kinds = []string{domain.FeedbackNotUseful, domain.FeedbackSooner, domain.FeedbackAlways, domain.FeedbackNote}

// Teach keeps a lesson in the user's words.
func (s *Service) Teach(ctx context.Context, botID, kind, text string) (domain.Lesson, error) {
	l := domain.Lesson{ID: domain.NewID(), BotID: botID, Kind: kind, Text: domain.Truncate(strings.TrimSpace(text), 300), CreatedAt: s.Now()}
	if !slices.Contains(kinds, kind) || l.Text == "" {
		return l, fmt.Errorf("%w: say what it is about, and one of %s", ErrInvalid, strings.Join(kinds, ", "))
	}
	if err := s.Store.AddLesson(ctx, l); err != nil {
		return l, err
	}
	s.changed(botID)
	return l, nil
}

// Judge takes the user's feedback on something they were told. The second
// one on the same thing takes the place of the first; "" takes it back.
func (s *Service) Judge(ctx context.Context, toldID, kind, note string) (domain.Told, error) {
	t, err := s.Store.Told(ctx, toldID)
	if err != nil {
		return t, err
	}
	if kind != "" && !slices.Contains(kinds, kind) {
		return t, fmt.Errorf("%w: unknown feedback %q", ErrInvalid, kind)
	}
	if err := s.Store.DeleteLesson(ctx, t.BotID, lessonOf(t.ID)); err != nil && t.Feedback != "" {
		s.Log.Warn("chief: take a lesson back", "err", err)
	}
	t.Feedback = kind
	if err := s.Store.PutTold(ctx, t); err != nil {
		return t, err
	}
	if kind != "" {
		text := t.Title + ": " + t.Text
		if n := strings.TrimSpace(note); n != "" {
			text = n + " (about: " + t.Title + ")"
		}
		if err := s.Store.AddLesson(ctx, domain.Lesson{ID: lessonOf(t.ID), BotID: t.BotID, Kind: kind, Text: domain.Truncate(text, 300), CreatedAt: s.Now()}); err != nil {
			return t, err
		}
	}
	s.changed(t.BotID)
	return t, nil
}

func lessonOf(toldID string) string { return "told-" + toldID }
