// Package chatlist keeps how the user arranged the list of bots and groups
// (pins, sections, hidden and muted chats), so that every device shows the
// same list.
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
	mu    sync.Mutex
}

// New returns a service.
func New(s *store.Store, bus events.Publisher, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: s, bus: bus, log: log}
}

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

// Muted reports whether the user wants no notifications from a chat.
func (s *Service) Muted(ctx context.Context, id string) bool {
	l, err := s.load(ctx)
	if err != nil {
		s.log.Error("chatlist: is it muted", "chat", id, "err", err)
	}
	return l.Chats[id].Muted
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
	return s.change(ctx, func(l *domain.ChatList, live map[string]bool) error {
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
