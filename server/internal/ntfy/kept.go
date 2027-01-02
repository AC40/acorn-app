package ntfy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

const (
	keptKey         = "ntfy_kept"
	maxKept         = 100
	keptFor         = 12 * time.Hour
	lookEvery       = 5 * time.Second
	goneFor         = 10 * time.Second
	timeToReconnect = time.Minute
	linesInOne      = 3
	inboxLink       = "acorn://inbox"
	refRequest      = "approval."
	refNote         = "note."
	refItem         = "item."
)

type keptState int

const (
	keptWaits keptState = iota
	keptQueued
	keptPosting
)

type kept struct {
	Kind  kind      `json:"kind"`
	Chat  string    `json:"chat"`
	Who   string    `json:"who"`
	Title string    `json:"title"`
	Body  string    `json:"body"`
	Link  string    `json:"link"`
	Ref   string    `json:"ref"`
	At    time.Time `json:"at"`
	state keptState
}

func (k kept) news() news {
	return news{kind: k.Kind, chat: k.Chat, who: k.Who, title: k.Title, body: k.Body, link: k.Link, ref: k.Ref}
}

func (s *Service) loadKept(ctx context.Context) {
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	s.started = time.Now()
	raw, err := s.Store.Setting(ctx, keptKey)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &s.kept)
	}
	if err != nil {
		s.Log.Error("ntfy: read the kept messages", "err", err)
	}
}

func (s *Service) saveKeptLocked(ctx context.Context) {
	left := []kept{}
	for _, k := range s.kept {
		if k.state != keptPosting {
			left = append(left, k)
		}
	}
	if err := s.Store.SetSetting(ctx, keptKey, string(domain.MustJSON(left))); err != nil {
		s.Log.Error("ntfy: save the kept messages", "err", err)
	}
}

func (s *Service) keepIfInUse(ctx context.Context, n news) bool {
	inUse := s.AppOnline(ctx)
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	othersWait := slices.ContainsFunc(s.kept, func(k kept) bool { return k.state == keptWaits })
	if !inUse && !othersWait {
		return false
	}
	if inUse {
		s.goneSince = time.Time{}
	}
	s.kept = slices.DeleteFunc(s.kept, func(k kept) bool { return k.Ref == n.ref })
	if len(s.kept) >= maxKept {
		s.kept = slices.DeleteFunc(s.kept, func(k kept) bool { return k.state == keptWaits && !s.stillWaits(ctx, k.Ref) })
	}
	s.kept = append(s.kept, kept{Kind: n.kind, Chat: n.chat, Who: n.who, Title: n.title, Body: domain.Truncate(n.body, 1000), Link: n.link, Ref: n.ref, At: time.Now()})
	if over := len(s.kept) - maxKept; over > 0 {
		s.kept = slices.Delete(s.kept, 0, over)
	}
	s.saveKeptLocked(ctx)
	return true
}

func (s *Service) sendKeptWhenGone(ctx context.Context) {
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	if !slices.ContainsFunc(s.kept, func(k kept) bool { return k.state == keptWaits }) {
		return
	}
	now := time.Now()
	if s.AppOnline(ctx) {
		s.goneSince = time.Time{}
		return
	}
	if s.goneSince.IsZero() {
		s.goneSince = now
	}
	if now.Sub(s.goneSince) < goneFor || now.Sub(s.started) < timeToReconnect {
		return
	}
	t, err := s.target(ctx)
	if err != nil {
		s.Log.Error("ntfy: kept messages not sent", "err", err)
		return
	}
	before := len(s.kept)
	s.kept = slices.DeleteFunc(s.kept, func(k kept) bool {
		return k.state == keptWaits && (now.Sub(k.At) > keptFor || !s.mayTell(ctx, t, k.news()) || !s.stillWaits(ctx, k.Ref))
	})
	var due []news
	for _, k := range s.kept {
		if k.state == keptWaits {
			due = append(due, k.news())
		}
	}
	if len(due) > 0 {
		select {
		case s.queue <- letter{to: t, at: now, news: due, wasKept: true}:
			s.setKeptLocked(due, keptQueued)
		default:
			s.Log.Warn("ntfy: kept messages wait longer, because too many wait for the server")
		}
	}
	if len(s.kept) != before {
		s.saveKeptLocked(ctx)
	}
}

func (s *Service) setKeptLocked(ns []news, state keptState) {
	for i, k := range s.kept {
		if slices.ContainsFunc(ns, func(n news) bool { return n.ref == k.Ref }) {
			s.kept[i].state = state
		}
	}
}

func (s *Service) markKept(ctx context.Context, l letter, state keptState) {
	if !l.wasKept {
		return
	}
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	s.setKeptLocked(l.news, state)
	s.saveKeptLocked(ctx)
}

func (s *Service) dropKept(ctx context.Context, l letter, told bool) {
	if !l.wasKept {
		return
	}
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	now := time.Now()
	s.kept = slices.DeleteFunc(s.kept, func(k kept) bool {
		return k.state != keptWaits && slices.ContainsFunc(l.news, func(n news) bool { return n.ref == k.Ref })
	})
	for ref, at := range s.toldLate {
		if now.Sub(at) > keptFor {
			delete(s.toldLate, ref)
		}
	}
	if told {
		for _, n := range l.news {
			s.toldLate[n.ref] = now
		}
	}
	s.saveKeptLocked(ctx)
}

func (s *Service) mayTell(ctx context.Context, t target, n news) bool {
	return t.Enabled && t.Topic != "" && t.wants(n.kind) && (n.chat == "" || !s.Muted(ctx, n.chat))
}

func (s *Service) stillWaits(ctx context.Context, ref string) bool {
	if id, ok := strings.CutPrefix(ref, refRequest); ok {
		a, err := s.Store.ApprovalRequest(ctx, id)
		return s.orNotKnown(a.State == domain.ApprovalPending, err)
	}
	if id, ok := strings.CutPrefix(ref, refNote); ok {
		n, err := s.Store.Notification(ctx, id)
		return s.orNotKnown(!n.Read && n.SnoozedUntil == nil, err)
	}
	it, err := s.Store.Item(ctx, strings.TrimPrefix(ref, refItem))
	if err != nil {
		return s.orNotKnown(false, err)
	}
	if g, err := s.Store.GroupByThread(ctx, it.ThreadID); err == nil {
		return it.Seq > g.LastReadSeq
	}
	b, err := s.Store.BotByThread(ctx, it.ThreadID)
	return s.orNotKnown(it.Seq > b.LastReadSeq, err)
}

func (s *Service) orNotKnown(waits bool, err error) bool {
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Log.Error("ntfy: does a message still wait", "err", err)
	}
	return err == nil && waits
}

func (s *Service) messageAbout(ctx context.Context, c Settings, ns []news, reminder bool) message {
	if len(ns) == 1 {
		m := s.message(ctx, c, ns[0])
		if reminder && c.FullText {
			m.Title = "Reminder: " + m.Title
		} else if reminder {
			m.Message = "Reminder: " + m.Message
		}
		return m
	}
	ns = slices.Clone(ns)
	slices.SortStableFunc(ns, func(a, b news) int { return min(int(a.kind), int(kindAnswer)) - min(int(b.kind), int(kindAnswer)) })
	m := message{Title: fmt.Sprintf("%d things wait for you", len(ns)), Click: inboxLink}
	if reminder {
		m.Title = fmt.Sprintf("Reminder: %d requests wait for you", len(ns))
	}
	var lines []string
	times := map[string]int{}
	oneChat := true
	for _, n := range ns {
		line := n.private()
		if times[line]++; times[line] == 1 {
			lines = append(lines, line)
		}
		oneChat = oneChat && n.chat == ns[0].chat
		m.Priority = max(m.Priority, priority(n.kind))
	}
	if oneChat {
		m.Click = ns[0].link
	}
	rest := 0
	for i, line := range lines {
		switch {
		case i >= linesInOne:
			rest += times[line]
		case times[line] > 1:
			lines[i] = fmt.Sprintf("%s (%d)", line, times[line])
		}
	}
	if rest > 0 {
		lines = append(lines[:linesInOne], fmt.Sprintf("and %d more", rest))
	}
	m.Message = strings.Join(lines, "\n")
	return m
}

func (s *Service) TakesRequests(ctx context.Context) bool {
	t, err := s.target(ctx)
	return err == nil && t.Enabled && t.Topic != "" && t.wants(kindApproval)
}

func (s *Service) ToldLate(requestID string) (at time.Time, stillKept bool) {
	s.keptMu.Lock()
	defer s.keptMu.Unlock()
	return s.toldLate[refRequest+requestID], slices.ContainsFunc(s.kept, func(k kept) bool { return k.Ref == refRequest+requestID })
}

func (s *Service) Remind(ctx context.Context, requests []domain.ApprovalRequest) {
	t, err := s.target(ctx)
	if err != nil {
		s.Log.Error("ntfy: reminder not sent", "err", err)
		return
	}
	l := letter{to: t, at: time.Now(), reminder: true}
	for _, r := range requests {
		if n := approval(ctx, s.Store, r); s.mayTell(ctx, t, n) {
			l.news = append(l.news, n)
		}
	}
	if len(l.news) == 0 {
		return
	}
	select {
	case s.queue <- l:
	default:
		s.Log.Warn("ntfy: reminder not sent, because too many wait for the server")
	}
}
