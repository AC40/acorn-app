// Package trash brings deleted things back (undo, Settings › Storage › Recently Deleted) and
// removes them for good when their time is over.
package trash

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"acorn/internal/bots"
	"acorn/internal/chatlist"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/groups"
	"acorn/internal/routines"
	"acorn/internal/store"
)

// SecretUndo is how long a deleted secret can come back. It is kept only
// in memory (still sealed): the database forgets it at once.
const SecretUndo = 2 * time.Minute

// Meetings is what the service needs of the meetings (package meetings).
type Meetings interface {
	// Drop removes the files of a meeting that goes for good.
	Drop(id string) error
	// Restored goes on with a meeting that came back.
	Restored(ctx context.Context, id string)
}

// Service restores and purges.
type Service struct {
	store    *store.Store
	bus      events.Publisher
	bots     *bots.Service
	groups   *groups.Service
	routines *routines.Service
	meetings Meetings
	list     *chatlist.Service
	log      *slog.Logger
	now      func() time.Time

	// mu keeps a restore and a purge of the same thing apart.
	mu      sync.Mutex
	secrets map[string]heldSecret
}

type heldSecret struct {
	secret store.SealedSecret
	until  time.Time
}

// New returns a service.
func New(s *store.Store, bus events.Publisher, b *bots.Service, g *groups.Service, r *routines.Service, m Meetings, l *chatlist.Service, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: s, bus: bus, bots: b, groups: g, routines: r, meetings: m, list: l, log: log, now: domain.Now, secrets: map[string]heldSecret{}}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// List returns what can come back, last deleted first. Deleted secrets are
// not listed: they can only be undone right away.
func (s *Service) List(ctx context.Context) ([]domain.DeletedThing, error) {
	return s.store.DeletedThings(ctx)
}

// DeleteSecret removes a secret and holds it for a short undo.
func (s *Service) DeleteSecret(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.store.SealedSecret(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteSecret(ctx, x.ID); err != nil {
		return err
	}
	s.secrets[x.ID] = heldSecret{x, s.now().Add(SecretUndo)}
	time.AfterFunc(SecretUndo+time.Second, s.dropSecrets)
	return nil
}

func (s *Service) dropSecrets() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, h := range s.secrets {
		if !h.until.After(s.now()) {
			delete(s.secrets, id)
		}
	}
}

// Restore brings a deleted thing back.
func (s *Service) Restore(ctx context.Context, kind, id string) (domain.RestoreResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := domain.RestoreResult{Kind: kind, ID: id}
	switch kind {
	case domain.DeletedBot:
		b, note, err := s.bots.Restore(ctx, id)
		if err != nil {
			return out, err
		}
		out.Name, out.Note = b.Name, note
		s.republishList(ctx)
	case domain.DeletedGroup:
		g, note, err := s.groups.Restore(ctx, id)
		if err != nil {
			return out, err
		}
		out.Name, out.Note = g.Name, note
		s.republishList(ctx)
	case domain.DeletedRoutine:
		r, err := s.routines.Restore(ctx, id)
		if err != nil {
			return out, err
		}
		out.Name = r.Name
	case domain.DeletedMemory, domain.DeletedRule:
		if err := s.store.Unmark(ctx, kind, id); err != nil {
			return out, err
		}
	case domain.DeletedNotification:
		if err := s.store.Unmark(ctx, kind, id); err != nil {
			return out, err
		}
		if n, err := s.store.Notification(ctx, id); err == nil {
			out.Name = n.Title
			s.bus.Publish(events.TypeNotificationUpdated, n)
		}
	case domain.DeletedMeeting:
		if err := s.store.Unmark(ctx, kind, id); err != nil {
			return out, err
		}
		if m, err := s.store.Meeting(ctx, id); err == nil {
			out.Name = m.Title
			s.bus.Publish(events.TypeMeetingUpdated, m.Listed())
			s.meetings.Restored(ctx, id)
		}
	case domain.DeletedSecret:
		h, ok := s.secrets[id]
		if !ok || !h.until.After(s.now()) {
			return out, store.ErrNotFound
		}
		if err := s.store.PutBackSecret(ctx, h.secret); err != nil {
			return out, err
		}
		delete(s.secrets, id)
		out.Name = h.secret.Name
	default:
		return out, store.ErrNotFound
	}
	s.bus.Publish(events.TypeDeletedChanged, struct{}{})
	return out, nil
}

// republishList sends the list again: a restored chat is back in its place.
func (s *Service) republishList(ctx context.Context) {
	if l, err := s.list.Get(ctx); err == nil {
		s.bus.Publish(events.TypeChatList, l)
	}
}

// Purge removes a deleted thing for good now.
func (s *Service) Purge(ctx context.Context, kind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.purge(ctx, kind, id); err != nil {
		return err
	}
	s.bus.Publish(events.TypeDeletedChanged, struct{}{})
	return nil
}

func (s *Service) purge(ctx context.Context, kind, id string) error {
	switch kind {
	case domain.DeletedBot:
		if err := s.bots.Purge(ctx, id); err != nil {
			return err
		}
		s.list.Forget(ctx, id)
		return nil
	case domain.DeletedGroup:
		g, err := s.store.DeletedGroup(ctx, id)
		if err != nil {
			return err
		}
		uploads, err := s.store.UploadsOfThread(ctx, g.ThreadID)
		if err != nil {
			return err
		}
		if err := s.store.PurgeGroup(ctx, id); err != nil {
			return err
		}
		s.bots.DropUploads(ctx, uploads)
		s.list.Forget(ctx, id)
		return nil
	case domain.DeletedMeeting:
		m, err := s.store.AnyMeeting(ctx, id)
		if err != nil {
			return err
		}
		if !m.Deleted {
			return store.ErrNotFound
		}
		// The files first: with the row gone, nobody would find them again.
		if err := s.meetings.Drop(id); err != nil {
			return err
		}
		return s.store.PurgeMeeting(ctx, id)
	default:
		return s.store.PurgeMarked(ctx, kind, id)
	}
}

// Sweep removes everything whose time is over and returns how many things
// went. One that fails is tried again at the next sweep.
func (s *Service) Sweep(ctx context.Context) int {
	list, err := s.store.DeletedThings(ctx)
	if err != nil {
		s.log.Error("trash: list", "err", err)
		return 0
	}
	n := 0
	for _, d := range list {
		if d.PurgeAt == nil || d.PurgeAt.After(s.now()) || ctx.Err() != nil {
			continue
		}
		switch err := s.Purge(ctx, d.Kind, d.ID); {
		case err == nil:
			n++
			s.log.Info("trash: removed for good", "kind", d.Kind, "id", d.ID)
		case !errors.Is(err, store.ErrNotFound): // restored meanwhile
			s.log.Error("trash: remove", "kind", d.Kind, "id", d.ID, "err", err)
		}
	}
	return n
}

// Run sweeps now and every hour until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		s.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
