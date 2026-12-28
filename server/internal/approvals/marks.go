package approvals

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

func (s *Service) MarkOutside(ctx context.Context, src outside.Source) {
	if src.BotID == "" && src.TurnID == "" {
		return
	}
	outside.Seen(ctx)
	info := s.Engine.TurnInfo(ctx, src.BotID, src.TurnID, "")
	if !info.Session.IsZero() {
		s.MarkSession(ctx, info.Session, src)
	}
}

func (s *Service) MarkSession(ctx context.Context, session domain.Session, src outside.Source) {
	bg := context.WithoutCancel(ctx)
	m := domain.OutsideMark{Session: session, BotID: src.BotID, TurnID: src.TurnID, Kind: src.Kind, At: domain.Now()}
	for _, a := range src.Senders {
		m.Senders = append(m.Senders, domain.Truncate(strings.ToLower(oneLine(Visible(a))), 254))
	}
	if len(m.Senders) == 0 {
		m.UntrustedLabel = cleanLabel(cmp.Or(src.Label, src.Kind))
	}
	if !s.addMark(bg, m) {
		return
	}
	if set := s.SafetySettings(bg); set.Strict && set.Review != domain.ReviewOff {
		s.Engine.WarmReviewer(src.BotID)
	}
}

func cleanLabel(l string) string { return domain.Truncate(oneLine(Visible(l)), 80) }

func (s *Service) addMark(ctx context.Context, m domain.OutsideMark) bool {
	if err := s.store.AddOutsideMark(ctx, m); err != nil {
		s.log.Error("approvals: mark a session", "err", err)
		return false
	}
	if err := s.store.NoteOutside(ctx, m.BotID, fileSystemNow()); err != nil {
		s.log.Error("approvals: note that a bot read outside text", "err", err)
	}
	return true
}

func fileSystemNow() time.Time { return time.Now() }

func (s *Service) ReadOutside(ctx context.Context, botID string) (since time.Time, ok bool) {
	since, ok, err := s.store.FirstOutside(ctx, botID)
	if err != nil {
		s.log.Error("approvals: read marks", "err", err)
		return time.Time{}, readWhenUnknown
	}
	return since, ok
}

func (s *Service) MarkKept(ctx context.Context, session domain.Session, src outside.Source) bool {
	_, ok := s.ReadOutside(ctx, src.BotID)
	if ok {
		s.MarkSession(ctx, session, src)
	}
	return ok
}

func (s *Service) PassMarks(ctx context.Context, from, to domain.Session, botID string) {
	if from == to {
		return
	}
	marks, err := s.marks(ctx, from)
	if err != nil {
		s.log.Error("approvals: read marks", "err", err)
		marks = unreadableMarks()
	}
	for _, m := range marks {
		m.Session, m.BotID = to, botID
		s.addMark(context.WithoutCancel(ctx), m)
	}
}

const readWhenUnknown = true

func unreadableMarks() []domain.OutsideMark {
	return []domain.OutsideMark{{Kind: "other", UntrustedLabel: "outside text", At: domain.Now()}}
}

func (s *Service) marks(ctx context.Context, session domain.Session) ([]domain.OutsideMark, error) {
	return s.store.OutsideMarks(ctx, session, time.Time{})
}

func (s *Service) ClearMarksOfEmptySession(ctx context.Context, session domain.Session) {
	_ = s.store.ClearOutsideMarks(ctx, session)
}

func (s *Service) KeepMarks(ctx context.Context, session, as domain.Session) {
	_ = s.store.ClearOutsideMarks(ctx, as)
	marks, err := s.marks(ctx, session)
	if err != nil {
		return
	}
	for _, m := range marks {
		m.Session = as
		if !s.addMark(ctx, m) {
			return
		}
	}
	_ = s.store.ClearOutsideMarks(ctx, session)
}

func (s *Service) Marked(ctx context.Context, session domain.Session) bool {
	marks, err := s.marks(ctx, session)
	return err != nil || len(marks) > 0
}

func labels(marks []domain.OutsideMark) []string {
	var out []string
	for _, m := range marks {
		if !slices.Contains(out, m.DisplayName()) {
			out = append(out, m.DisplayName())
		}
	}
	return out
}
