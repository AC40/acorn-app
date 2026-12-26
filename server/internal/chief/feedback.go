package chief

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

var kinds = []string{domain.FeedbackNotUseful, domain.FeedbackSooner, domain.FeedbackAlways, domain.FeedbackNote}

// Teach keeps a lesson in the user's words.
func (s *Service) Teach(ctx context.Context, botID, kind, text string) (domain.Lesson, error) {
	l := domain.Lesson{ID: domain.NewID(), BotID: botID, Kind: kind, Text: domain.Truncate(strings.TrimSpace(text), 300), CreatedAt: s.Now()}
	if !slices.Contains(kinds, kind) || l.Text == "" {
		return l, invalid("say what it is about, and one of " + strings.Join(kinds, ", "))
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
		return t, invalid(fmt.Sprintf("unknown feedback %q", kind))
	}
	l := domain.Lesson{ID: aboutTold + t.ID, BotID: t.BotID, Kind: kind, Text: lessonOf(t, strings.TrimSpace(note)), CreatedAt: s.Now()}
	if err := s.Store.SetFeedback(ctx, t.ID, l); err != nil {
		return t, err
	}
	t.Feedback = kind
	s.changed(t.BotID)
	return t, nil
}

// aboutTold starts the id of a lesson that the user made by feedback on a
// message. The rest is the id of the message.
const aboutTold = "told-"

// lessonOf is the text of a lesson about a message: the note of the user and
// the title, or without a note the message.
func lessonOf(t domain.Told, note string) string {
	if note == "" {
		return domain.Truncate(t.Title+": "+t.Text, 300)
	}
	return domain.Truncate(note, 200) + about(t)
}

func about(t domain.Told) string { return " (about: " + domain.Truncate(t.Title, 80) + ")" }

// lessons writes the lessons for the system prompt. Only the user makes a
// lesson, but the bot wrote the message that it is about, maybe from a mail:
// words of it must not read as a rule of the user, so they are in messages.
func (s *Service) lessons(ctx context.Context, botID string) (rules, messages string, err error) {
	l, err := s.Store.Lessons(ctx, botID, maxLessons)
	if err != nil {
		return "", "", err
	}
	n := 0
	for _, x := range l {
		text := oneLine(x.Text)
		if id, ok := strings.CutPrefix(x.ID, aboutTold); ok {
			t, err := s.Store.Told(ctx, id)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return "", "", err
			}
			n++
			messages += fmt.Sprintf("Message %d: %s\n", n, text)
			text = fmt.Sprintf("something like message %d below", n)
			if note, ok := strings.CutSuffix(x.Text, about(t)); ok && x.Text != lessonOf(t, "") {
				text = fmt.Sprintf("%s (about message %d below)", oneLine(note), n)
			}
		}
		switch x.Kind {
		case domain.FeedbackNotUseful:
			text = "Was not useful, do not interrupt for something like it: " + text
		case domain.FeedbackSooner:
			text = "[" + ruleID(x) + "] Should have come sooner, tell such a thing at once: " + text
		case domain.FeedbackAlways:
			text = "[" + ruleID(x) + "] Always tell at once: " + text
		default:
			text = "[" + ruleID(x) + "] " + text
		}
		rules += "- " + text + "\n"
	}
	return rules, messages, nil
}

func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " ") }

// ruleID is a short id of a lesson, for the model.
func ruleID(l domain.Lesson) string { return "r" + strings.ToLower(l.ID[max(0, len(l.ID)-5):]) }
