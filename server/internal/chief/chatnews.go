package chief

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// The chat is one long session. Meanwhile the runs beside it read mail, close
// work and correct facts, and the chat would go on with what it knew in the
// morning. So each message of the user brings along what has changed.

const (
	chatNewsPrefix = "chief.chat."
	// chatNewsBack is how far a new session looks back.
	chatNewsBack  = 48 * time.Hour
	maxChatNews   = 25
	chatNewsRunes = 900 // a long note must not lose its end, where the news often is
)

// ChatNews returns what has changed since the user's last message ("" =
// nothing), and whose words are in it. fresh: the session knows nothing yet.
func (s *Service) ChatNews(ctx context.Context, botID string, fresh bool) (text string, from []string) {
	c, err := s.Settings(ctx, botID)
	if err != nil || !c.On {
		return "", nil
	}
	now := s.Now()
	since := now.Add(-chatNewsBack)
	if v, err := s.Store.Setting(ctx, chatNewsPrefix+botID); err == nil {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil && !(fresh && t.After(since)) {
			since = t
		}
	}
	if err := s.Store.SetSetting(ctx, chatNewsPrefix+botID, now.UTC().Format(time.RFC3339Nano)); err != nil {
		s.Log.Error("chief: keep the time of the chat", "err", err)
	}
	loc := s.loc(ctx)
	type line struct {
		at   time.Time
		text string
	}
	var lines []line
	if c.WorkList {
		open, _ := s.Store.OpenWork(ctx, botID)
		closed, _ := s.Store.ClosedWork(ctx, botID, since)
		for _, w := range slices.Concat(open, closed) {
			if !w.UpdatedAt.After(since) || s.fromChat(w) {
				continue
			}
			how := "Open work, new or changed: "
			if w.State != domain.WorkOpen {
				how = "Not open any more: "
			}
			for _, src := range []string{w.Source, w.ClaimFrom} {
				if src != "" && src != "chat" && src != "user" && !slices.Contains(from, src) {
					from = append(from, src)
				}
			}
			lines = append(lines, line{w.UpdatedAt, how + strings.TrimPrefix(strings.TrimSpace(s.lines(ctx, []domain.WorkItem{w})), "- ")})
		}
	}
	// What a run told the user is in the chat already, and came from mail.
	if told, _ := s.Store.ToldSince(ctx, botID, since); slices.ContainsFunc(told, func(t domain.Told) bool { return t.State == domain.ToldSent }) {
		from = append(from, "What your runs told the user")
	}
	mem, _ := s.Store.Memories(ctx, store.MemoryFilter{BotID: botID, IncludeShared: true, Limit: 200})
	for _, m := range mem {
		if m.Source != domain.SourceOutside || !m.UpdatedAt.After(since) {
			continue
		}
		lines = append(lines, line{m.UpdatedAt, "Fact: " + m.Content + " (says " + m.SaidBy + ")"})
		if !slices.Contains(from, m.SaidBy) {
			from = append(from, m.SaidBy)
		}
	}
	if len(lines) == 0 {
		return "", from
	}
	slices.SortStableFunc(lines, func(a, b line) int { return a.at.Compare(b.at) })
	if len(lines) > maxChatNews {
		lines = lines[len(lines)-maxChatNews:]
	}
	var b strings.Builder
	b.WriteString("[Changed by your runs in the background, from mail and calendar. It counts more than what you said or knew in this chat before:\n")
	for _, l := range lines {
		fmt.Fprintf(&b, "- %s: %s\n", l.at.In(loc).Format("Mon 2 Jan 15:04"), domain.Truncate(strings.ReplaceAll(l.text, "\n", " "), chatNewsRunes))
	}
	b.WriteString("Use it when it matters for the answer; do not report it.]\n\n")
	return b.String(), from
}

// chatChanged remembers that the chat itself made this change.
func (s *Service) chatChanged(w domain.WorkItem) {
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	if s.byChat == nil || len(s.byChat) > 1000 {
		s.byChat = map[string]time.Time{}
	}
	s.byChat[w.ID] = w.UpdatedAt
}

func (s *Service) fromChat(w domain.WorkItem) bool {
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	t, ok := s.byChat[w.ID]
	return ok && t.UnixMilli() == w.UpdatedAt.UnixMilli()
}
