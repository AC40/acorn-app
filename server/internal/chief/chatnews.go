package chief

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/outside"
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
func (s *Service) ChatNews(ctx context.Context, botID string, fresh bool) (text string, from []outside.Source) {
	text, from, err := s.chatNews(ctx, botID, fresh)
	if err != nil {
		// The next message brings them: the time of the last news stays.
		s.Log.Error("chief: read the news for the chat", "bot", botID, "err", err)
		return "", nil
	}
	return text, from
}

type news struct {
	at   time.Time
	text string
}

func (s *Service) chatNews(ctx context.Context, botID string, fresh bool) (string, []outside.Source, error) {
	c, err := s.Settings(ctx, botID)
	if err != nil || !c.On {
		return "", nil, err
	}
	now := s.Now()
	since := now.Add(-chatNewsBack)
	v, err := s.Store.Setting(ctx, chatNewsPrefix+botID)
	if err != nil {
		return "", nil, err
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil && !(fresh && t.After(since)) {
		since = t
	}
	var lines []news
	var from []outside.Source
	heard := func(w domain.WorkSource) {
		from = append(from, outside.Source{Kind: "mail", Senders: w.Senders, Label: w.String()})
	}
	byRun, byUser := false, false
	if c.WorkList {
		open, err := s.Store.OpenWork(ctx, botID)
		if err != nil {
			return "", nil, err
		}
		closed, err := s.Store.ClosedWork(ctx, botID, since)
		if err != nil {
			return "", nil, err
		}
		for _, w := range slices.Concat(open, closed) {
			if !w.UpdatedAt.After(since) || w.ChangedBy == domain.ChangedByChat {
				continue
			}
			how := "Open work, new or changed: "
			if w.State != domain.WorkOpen {
				how = "Not open any more: "
			}
			if w.ChangedBy == domain.ChangedByUser {
				how, byUser = "By the user, in the app. "+how, true
			} else {
				byRun = true
			}
			if isOutside(w) {
				heard(w.Source)
			}
			if !w.ClaimFrom.IsZero() {
				heard(w.ClaimFrom)
			}
			lines = append(lines, news{w.UpdatedAt, how + strings.TrimPrefix(strings.TrimSpace(s.lines(ctx, []domain.WorkItem{w})), "- ")})
		}
	}
	// What a run told the user is in the chat already, and came from mail.
	told, err := s.Store.ToldSince(ctx, botID, since)
	if err != nil {
		return "", nil, err
	}
	if slices.ContainsFunc(told, func(t domain.Told) bool { return t.State == domain.ToldSent }) {
		heard(domain.WorkSource{By: domain.WorkByOthers, Label: "What your runs told the user"})
	}
	mem, err := s.Store.Memories(ctx, store.MemoryFilter{BotID: botID, IncludeShared: true, Limit: 200})
	if err != nil {
		return "", nil, err
	}
	for _, m := range mem {
		if m.Source != domain.SourceOutside || !m.UpdatedAt.After(since) {
			continue
		}
		byRun = true
		heard(domain.WorkSource{By: domain.WorkByOthers, Label: m.SaidBy})
		lines = append(lines, news{m.UpdatedAt, "Fact: " + m.Content + " (says " + m.SaidBy + ")"})
	}
	if err := s.Store.SetSetting(ctx, chatNewsPrefix+botID, now.UTC().Format(time.RFC3339Nano)); err != nil {
		return "", nil, err
	}
	if len(lines) == 0 {
		return "", from, nil
	}
	who := "your runs in the background, from mail and calendar"
	if byUser && byRun {
		who += ", and by the user, in the app"
	} else if byUser {
		who = "the user, in the app"
	}
	slices.SortStableFunc(lines, func(a, b news) int { return a.at.Compare(b.at) })
	lines = lines[max(0, len(lines)-maxChatNews):]
	loc := s.loc(ctx)
	var b strings.Builder
	b.WriteString("[Changed by " + who + ". It counts more than what you said or knew in this chat before:\n")
	for _, l := range lines {
		fmt.Fprintf(&b, "- %s: %s\n", l.at.In(loc).Format("Mon 2 Jan 15:04"), domain.Truncate(strings.ReplaceAll(l.text, "\n", " "), chatNewsRunes))
	}
	b.WriteString("Use it when it matters for the answer; do not report it.]\n\n")
	return b.String(), from, nil
}
