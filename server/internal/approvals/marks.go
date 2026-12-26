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

// What a session has read from outside. The mark stays as long as the words do.

// MarkOutside notes that a turn read text of other people (outside.Marker). It
// may be called often.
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

// MarkSession is MarkOutside for a session that is known.
func (s *Service) MarkSession(ctx context.Context, session domain.Session, src outside.Source) {
	bg := context.WithoutCancel(ctx)
	m := domain.OutsideMark{Session: session, BotID: src.BotID, TurnID: src.TurnID, Kind: src.Kind, At: domain.Now()}
	for _, a := range src.Senders { // no address is longer than that
		m.Senders = append(m.Senders, domain.Truncate(strings.ToLower(oneLine(Visible(a))), 254))
	}
	if len(m.Senders) == 0 {
		m.Label = cleanLabel(cmp.Or(src.Label, src.Kind))
	}
	if !s.addMark(bg, m) {
		return
	}
	if set := s.SafetySettings(bg); set.Strict && set.Review != domain.ReviewOff {
		s.Engine.WarmReviewer(src.BotID)
	}
}

// cleanLabel makes a label of what may be the words of a stranger: a file
// name, an address. It is one short line without anything invisible.
func cleanLabel(l string) string { return domain.Truncate(oneLine(Visible(l)), 80) }

func (s *Service) addMark(ctx context.Context, m domain.OutsideMark) bool {
	if err := s.store.AddOutsideMark(ctx, m); err != nil {
		s.log.Error("approvals: mark a session", "err", err)
		return false
	}
	if err := s.store.NoteOutside(ctx, m.BotID, wallNow()); err != nil {
		s.log.Error("approvals: note that a bot read outside text", "err", err)
	}
	return true
}

// wallNow is the clock of the file system: it is compared with the
// times of files (package evidence). The month test (eval/month)
// moves the clock of the server, but not the one of the disk.
func wallNow() time.Time { return time.Now() }

// ReadOutside returns when a bot first read text of others in any of its
// sessions, also in those that are over ("" = any bot). What it wrote down
// since then can hold such text: its history, its reports, its files.
func (s *Service) ReadOutside(ctx context.Context, botID string) (since time.Time, ok bool) {
	since, ok, err := s.store.FirstOutside(ctx, botID)
	if err != nil {
		s.log.Error("approvals: read marks", "err", err)
		return time.Time{}, true // the safe side
	}
	return since, ok
}

// MarkKept marks a session that reads what its bot has kept from earlier
// work, when that can hold text of others.
func (s *Service) MarkKept(ctx context.Context, session domain.Session, src outside.Source) bool {
	_, ok := s.ReadOutside(ctx, src.BotID)
	if ok {
		s.MarkSession(ctx, session, src)
	}
	return ok
}

// PassMarks gives a session the marks of another one whose words it reads: a
// task and its bot, a bot and the one that wrote to it.
func (s *Service) PassMarks(ctx context.Context, from, to domain.Session, botID string) {
	if from == to {
		return
	}
	marks, err := s.marks(ctx, from)
	if err != nil {
		s.log.Error("approvals: read marks", "err", err)
		marks = []domain.OutsideMark{{Kind: "other", Label: "outside text", At: domain.Now()}} // the safe side
	}
	for _, m := range marks {
		m.Session, m.BotID = to, botID
		s.addMark(context.WithoutCancel(ctx), m)
	}
}

// marks lists what a session has read. A mark has no end of its own: the
// words stay in the session as long as the session does, and a summary or a
// transcript takes them along (ClearMarks).
func (s *Service) marks(ctx context.Context, session domain.Session) ([]domain.OutsideMark, error) {
	return s.store.OutsideMarks(ctx, session, time.Time{})
}

// ClearMarks forgets what a session read, when it starts with an empty memory.
func (s *Service) ClearMarks(ctx context.Context, session domain.Session) {
	_ = s.store.ClearOutsideMarks(ctx, session)
}

// KeepMarks moves the marks of a session aside, under another name.
func (s *Service) KeepMarks(ctx context.Context, session, as domain.Session) {
	_ = s.store.ClearOutsideMarks(ctx, as)
	marks, err := s.marks(ctx, session)
	if err != nil {
		return // they stay, which is the safe side
	}
	for _, m := range marks {
		m.Session = as
		if !s.addMark(ctx, m) {
			return
		}
	}
	s.ClearMarks(ctx, session)
}

// Marked reports whether a session has read text of others.
func (s *Service) Marked(ctx context.Context, session domain.Session) bool {
	marks, err := s.marks(ctx, session)
	return err != nil || len(marks) > 0
}

// labels names each source once.
func labels(marks []domain.OutsideMark) []string {
	var out []string
	for _, m := range marks {
		if !slices.Contains(out, m.Name()) {
			out = append(out, m.Name())
		}
	}
	return out
}
