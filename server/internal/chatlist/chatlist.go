// Package chatlist keeps how the user arranged the list of bots and groups
// (pins, sections, hidden, muted and snoozed chats), so that every device
// shows the same list, and ends snoozes when their time is over.
package chatlist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

const settingKey = "chat_list"

// Limits of what a user can make.
const (
	MaxSections    = 50
	MaxSectionName = 60
)

// ErrInvalid wraps validation errors; the text is for people.
var ErrInvalid = errors.New("invalid list change")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Service keeps the list.
type Service struct {
	store *store.Store
	bus   events.Publisher
	log   *slog.Logger
	now   func() time.Time
	mu    sync.Mutex
	wake  chan struct{}
}

// New returns a service. Run must be started to end snoozes.
func New(s *store.Store, bus events.Publisher, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: s, bus: bus, log: log, now: domain.Now, wake: make(chan struct{}, 1)}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

func (s *Service) load(ctx context.Context) (domain.ChatList, error) {
	l := domain.ChatList{}
	v, err := s.store.Setting(ctx, settingKey)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return l, err
	}
	if v != "" {
		if err := json.Unmarshal([]byte(v), &l); err != nil {
			s.log.Error("chatlist: the saved list cannot be read; starting a new one", "err", err)
			l = domain.ChatList{}
		}
	}
	l.Pins, l.Sections = domain.NonNil(l.Pins), domain.NonNil(l.Sections)
	if l.Chats == nil {
		l.Chats = map[string]domain.ChatPlace{}
	}
	return l, nil
}

func (s *Service) live(ctx context.Context) (map[string]bool, error) {
	bs, err := s.store.Bots(ctx)
	if err != nil {
		return nil, err
	}
	gs, err := s.store.Groups(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, b := range bs {
		out[b.ID] = true
	}
	for _, g := range gs {
		out[g.ID] = true
	}
	return out, nil
}

// visible leaves out deleted chats. They stay in the saved list, so that a
// restored bot is back in its old place.
func visible(l domain.ChatList, live map[string]bool) domain.ChatList {
	out := domain.ChatList{Pins: []string{}, Sections: l.Sections, Chats: map[string]domain.ChatPlace{}}
	for _, id := range l.Pins {
		if live[id] {
			out.Pins = append(out.Pins, id)
		}
	}
	for id, p := range l.Chats {
		if live[id] {
			out.Chats[id] = p
		}
	}
	return out
}

// Get returns the list.
func (s *Service) Get(ctx context.Context) (domain.ChatList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.load(ctx)
	if err != nil {
		return l, err
	}
	live, err := s.live(ctx)
	return visible(l, live), err
}

// change applies fn to the saved list, saves and publishes it.
func (s *Service) change(ctx context.Context, fn func(l *domain.ChatList, live map[string]bool) error) (domain.ChatList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.load(ctx)
	if err != nil {
		return l, err
	}
	live, err := s.live(ctx)
	if err != nil {
		return l, err
	}
	if err := fn(&l, live); err != nil {
		return l, err
	}
	for id, p := range l.Chats {
		if p == (domain.ChatPlace{}) {
			delete(l.Chats, id)
		}
	}
	b, err := json.Marshal(l)
	if err != nil {
		return l, err
	}
	if err := s.store.SetSetting(ctx, settingKey, string(b)); err != nil {
		return l, err
	}
	out := visible(l, live)
	s.bus.Publish(events.TypeChatList, out)
	return out, nil
}

func without(ids []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(x string) bool { return x == id })
}

// SetChat changes the place of one chat.
func (s *Service) SetChat(ctx context.Context, id string, in domain.ChatPlaceInput) (domain.ChatList, error) {
	out, err := s.change(ctx, func(l *domain.ChatList, live map[string]bool) error {
		if !live[id] {
			return store.ErrNotFound
		}
		p := l.Chats[id]
		if in.SectionID.Set {
			p.SectionID = ""
			if !in.SectionID.Null && in.SectionID.Value != "" {
				if !slices.ContainsFunc(l.Sections, func(x domain.ChatSection) bool { return x.ID == in.SectionID.Value }) {
					return invalid("that section does not exist any more")
				}
				p.SectionID = in.SectionID.Value
			}
			// Moving a chat somewhere takes it out of the pins.
			if in.Pinned == nil {
				l.Pins = without(l.Pins, id)
			}
		}
		if in.Hidden != nil {
			p.Hidden = *in.Hidden
		}
		if in.Muted != nil {
			p.Muted = *in.Muted
		}
		if in.SnoozedUntil.Set {
			// ReturnedAt stays, so that an undone snooze leaves the chat in its place.
			p.SnoozedUntil = nil
			if !in.SnoozedUntil.Null {
				if !in.SnoozedUntil.Value.After(s.now()) {
					return invalid("choose a time in the future")
				}
				t := in.SnoozedUntil.Value.UTC()
				p.SnoozedUntil = &t
			}
		}
		if in.Pinned != nil {
			l.Pins = without(l.Pins, id)
			if *in.Pinned {
				l.Pins = append(l.Pins, id)
				p.Hidden = false
			}
		}
		l.Chats[id] = p
		return nil
	})
	s.poke()
	return out, err
}

// SetPins makes ids the pinned chats, in this order.
func (s *Service) SetPins(ctx context.Context, ids []string) (domain.ChatList, error) {
	return s.change(ctx, func(l *domain.ChatList, live map[string]bool) error {
		pins := []string{}
		for _, id := range ids {
			if live[id] && !slices.Contains(pins, id) {
				pins = append(pins, id)
				if p, ok := l.Chats[id]; ok && p.Hidden {
					p.Hidden = false
					l.Chats[id] = p
				}
			}
		}
		// Deleted chats keep their pin for a restore.
		for _, id := range l.Pins {
			if !live[id] && !slices.Contains(pins, id) {
				pins = append(pins, id)
			}
		}
		l.Pins = pins
		return nil
	})
}

func sectionName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", invalid("a section needs a name")
	}
	if len([]rune(name)) > MaxSectionName {
		return "", invalid("a section name has at most %d characters", MaxSectionName)
	}
	return name, nil
}

// AddSection makes a section.
func (s *Service) AddSection(ctx context.Context, in domain.ChatSectionInput) (domain.ChatList, error) {
	return s.change(ctx, func(l *domain.ChatList, live map[string]bool) error {
		name, err := sectionName(domain.Deref(in.Name))
		if err != nil {
			return err
		}
		if len(l.Sections) >= MaxSections {
			return invalid("there can be at most %d sections", MaxSections)
		}
		sec := domain.ChatSection{ID: domain.NewID(), Name: name}
		at := len(l.Sections)
		if in.Index != nil {
			at = min(max(*in.Index, 0), len(l.Sections))
		}
		l.Sections = slices.Insert(l.Sections, at, sec)
		for _, id := range in.ChatIDs {
			if live[id] {
				p := l.Chats[id]
				p.SectionID = sec.ID
				l.Chats[id] = p
				l.Pins = without(l.Pins, id)
			}
		}
		return nil
	})
}

// UpdateSection renames, folds or moves a section.
func (s *Service) UpdateSection(ctx context.Context, id string, in domain.ChatSectionInput) (domain.ChatList, error) {
	return s.change(ctx, func(l *domain.ChatList, _ map[string]bool) error {
		i := slices.IndexFunc(l.Sections, func(x domain.ChatSection) bool { return x.ID == id })
		if i < 0 {
			return store.ErrNotFound
		}
		sec := l.Sections[i]
		if in.Name != nil {
			name, err := sectionName(*in.Name)
			if err != nil {
				return err
			}
			sec.Name = name
		}
		if in.Folded != nil {
			sec.Folded = *in.Folded
		}
		l.Sections[i] = sec
		if in.Index != nil {
			l.Sections = slices.Delete(l.Sections, i, i+1)
			l.Sections = slices.Insert(l.Sections, min(max(*in.Index, 0), len(l.Sections)), sec)
		}
		return nil
	})
}

// DeleteSection removes a section; its chats go back to the main list.
func (s *Service) DeleteSection(ctx context.Context, id string) (domain.ChatList, error) {
	return s.change(ctx, func(l *domain.ChatList, _ map[string]bool) error {
		i := slices.IndexFunc(l.Sections, func(x domain.ChatSection) bool { return x.ID == id })
		if i < 0 {
			return store.ErrNotFound
		}
		l.Sections = slices.Delete(l.Sections, i, i+1)
		for chat, p := range l.Chats {
			if p.SectionID == id {
				p.SectionID = ""
				l.Chats[chat] = p
			}
		}
		return nil
	})
}

// Forget drops everything about a chat that is gone for good.
func (s *Service) Forget(ctx context.Context, id string) {
	_, err := s.change(ctx, func(l *domain.ChatList, _ map[string]bool) error {
		l.Pins = without(l.Pins, id)
		delete(l.Chats, id)
		return nil
	})
	if err != nil {
		s.log.Error("chatlist: forget", "chat", id, "err", err)
	}
}

// SnoozeNotification hides an inbox note until a time, or shows it again.
func (s *Service) SnoozeNotification(ctx context.Context, id string, until *time.Time) (domain.Notification, error) {
	if until != nil && !until.After(s.now()) {
		return domain.Notification{}, invalid("choose a time in the future")
	}
	if err := s.store.SnoozeNotification(ctx, id, until); err != nil {
		return domain.Notification{}, err
	}
	s.poke()
	n, err := s.store.Notification(ctx, id)
	if err == nil {
		s.bus.Publish(events.TypeNotificationUpdated, n)
	}
	return n, err
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run ends snoozes until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		t := time.NewTimer(s.Tick(ctx))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// Tick ends the snoozes that are over and returns how long to sleep. It
// looks again at least once a minute: the computer may have slept.
func (s *Service) Tick(ctx context.Context) time.Duration {
	sleep := time.Minute
	now := s.now()
	next := func(at *time.Time) {
		if at != nil {
			sleep = min(sleep, max(at.Sub(now), 10*time.Millisecond))
		}
	}
	s.mu.Lock()
	l, err := s.load(ctx)
	s.mu.Unlock()
	if err != nil {
		s.log.Error("chatlist: load", "err", err)
		return sleep
	}
	due := false
	for _, p := range l.Chats {
		if p.SnoozedUntil != nil && !p.SnoozedUntil.After(now) {
			due = true
		} else {
			next(p.SnoozedUntil)
		}
	}
	if due {
		if _, err := s.change(ctx, func(l *domain.ChatList, _ map[string]bool) error {
			for id, p := range l.Chats {
				if p.SnoozedUntil != nil && !p.SnoozedUntil.After(now) {
					at := now
					p.SnoozedUntil, p.ReturnedAt = nil, &at
					l.Chats[id] = p
				}
			}
			return nil
		}); err != nil {
			s.log.Error("chatlist: end snooze", "err", err)
		}
	}
	back, err := s.store.WakeNotifications(ctx, now)
	if err != nil {
		s.log.Error("chatlist: end note snooze", "err", err)
	}
	for _, n := range back {
		s.bus.Publish(events.TypeNotificationUpdated, n)
	}
	if at, err := s.store.NextNotificationWake(ctx); err == nil {
		next(at)
	}
	return sleep
}
