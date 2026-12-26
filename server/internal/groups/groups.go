// Package groups keeps the group chats: their names, their members and what
// happens to them when a group or one of its bots is deleted or comes back.
// The engine runs what is said in them.
package groups

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// ErrInvalid wraps group validation errors; the text is for people.
var ErrInvalid = errors.New("invalid group")

// Engine is what the service needs from the engine.
type Engine interface {
	GroupStatusOf(groupID string) domain.GroupStatus
	// StopSession ends the session of a member that left.
	StopSession(session domain.Session)
	// StopGroup ends the work of a deleted group.
	StopGroup(ctx context.Context, groupID string)
}

// Service manages groups.
type Service struct {
	store     *store.Store
	bus       events.Publisher
	approvals *approvals.Service
	engine    Engine
}

// New returns a service.
func New(s *store.Store, bus events.Publisher, a *approvals.Service, e Engine) *Service {
	return &Service{store: s, bus: bus, approvals: a, engine: e}
}

// List returns the live groups with their status.
func (s *Service) List(ctx context.Context) ([]domain.Group, error) {
	gs, err := s.store.Groups(ctx)
	if err != nil {
		return nil, err
	}
	for i := range gs {
		gs[i].Status = s.engine.GroupStatusOf(gs[i].ID)
	}
	return gs, nil
}

// Get returns one live group with its status.
func (s *Service) Get(ctx context.Context, id string) (domain.Group, error) {
	g, err := s.store.Group(ctx, id)
	if err == nil {
		g.Status = s.engine.GroupStatusOf(g.ID)
	}
	return g, err
}

// changed tells the apps how a group is now, and returns it.
func (s *Service) changed(ctx context.Context, id string) (domain.Group, error) {
	g, err := s.Get(ctx, id)
	if err == nil {
		s.bus.Publish(events.TypeGroupUpdated, g)
	}
	return g, err
}

// cleanMembers checks a member list: 2–10 live bots, each once.
func (s *Service) cleanMembers(ctx context.Context, ids []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		b, err := s.store.Bot(ctx, strings.TrimPrefix(strings.TrimSpace(id), "@"))
		if err != nil {
			return nil, fmt.Errorf("%w: there is no bot %q", ErrInvalid, id)
		}
		if !seen[b.ID] {
			seen[b.ID] = true
			out = append(out, b.ID)
		}
	}
	if len(out) < domain.GroupMinMembers || len(out) > domain.GroupMaxMembers {
		return nil, fmt.Errorf("%w: a group has %d to %d bots", ErrInvalid, domain.GroupMinMembers, domain.GroupMaxMembers)
	}
	return out, nil
}

func cleanMaxAnswers(n *int, def int) (int, error) {
	if n == nil {
		return def, nil
	}
	if *n < 1 || *n > domain.GroupMaxMembers {
		return 0, fmt.Errorf("%w: maxAnswers is 1 to %d", ErrInvalid, domain.GroupMaxMembers)
	}
	return *n, nil
}

// nameMax is the most characters of a group's name.
const nameMax = 80

// defaultName joins the members' names: "Ana, Ben and Cy".
func (s *Service) defaultName(ctx context.Context, ids []string) string {
	var names []string
	for _, id := range ids {
		if b, err := s.store.Bot(ctx, id); err == nil {
			names = append(names, b.Name)
		}
	}
	return joinNames(names)
}

// joinNames is "Ana, Ben and Cy" or "Ana, Ben, Cy and 2 more". Long names
// leave fewer of them, so that it is never longer than a name may be. The
// apps show the same name before the group is made (BotGroup.defaultName).
func joinNames(names []string) string {
	if len(names) == 0 {
		return "Group"
	}
	for shown := min(len(names), 3); shown >= 1; shown-- {
		name := strings.Join(names[:shown], ", ")
		if rest := len(names) - shown; rest > 0 {
			name += fmt.Sprintf(" and %d more", rest)
		} else if shown > 1 {
			name = strings.Join(names[:shown-1], ", ") + " and " + names[shown-1]
		}
		if len([]rune(name)) <= nameMax {
			return name
		}
	}
	more := ""
	if len(names) > 1 {
		more = fmt.Sprintf(" and %d more", len(names)-1)
	}
	return string([]rune(names[0])[:nameMax-1-len(more)]) + "…" + more
}

// Create makes a group with its thread.
func (s *Service) Create(ctx context.Context, in domain.GroupInput) (domain.Group, error) {
	members, err := s.cleanMembers(ctx, in.MemberIDs)
	if err != nil {
		return domain.Group{}, err
	}
	maxAnswers, err := cleanMaxAnswers(in.MaxAnswers, domain.GroupDefaultMaxAnswers)
	if err != nil {
		return domain.Group{}, err
	}
	name := strings.TrimSpace(domain.Deref(in.Name))
	if name == "" {
		name = s.defaultName(ctx, members)
	}
	if len([]rune(name)) > nameMax {
		return domain.Group{}, fmt.Errorf("%w: the name is longer than 80 characters", ErrInvalid)
	}
	now := domain.Now()
	g := domain.Group{ID: domain.NewID(), Name: name, MemberIDs: members, MaxAnswers: maxAnswers,
		ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := s.store.CreateGroup(ctx, g); err != nil {
		return g, err
	}
	return s.changed(ctx, g.ID)
}

// Update changes the name, the members (in order, the first leads) or
// the number of answers.
func (s *Service) Update(ctx context.Context, id string, in domain.GroupInput) (domain.Group, error) {
	g, err := s.store.Group(ctx, id)
	if err != nil {
		return g, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return g, fmt.Errorf("%w: the name is empty", ErrInvalid)
		}
		if len([]rune(name)) > nameMax {
			return g, fmt.Errorf("%w: the name is longer than 80 characters", ErrInvalid)
		}
		g.Name = name
	}
	var removed []string
	if in.MemberIDs != nil {
		members, err := s.cleanMembers(ctx, in.MemberIDs)
		if err != nil {
			return g, err
		}
		keep := map[string]bool{}
		for _, m := range members {
			keep[m] = true
		}
		for _, m := range g.MemberIDs {
			if !keep[m] {
				removed = append(removed, m)
			}
		}
		g.MemberIDs = members
	}
	if g.MaxAnswers, err = cleanMaxAnswers(in.MaxAnswers, g.MaxAnswers); err != nil {
		return g, err
	}
	g.UpdatedAt = domain.Now()
	if err := s.store.UpdateGroup(ctx, g); err != nil {
		return g, err
	}
	for _, m := range removed {
		s.engine.StopSession(domain.GroupSession(m, g.ID))
	}
	return s.changed(ctx, g.ID)
}

// Delete stops the group's work and removes it. Its bots stay; their
// sessions for the group are forgotten. The thread stays in the database.
func (s *Service) Delete(ctx context.Context, id string) error {
	g, err := s.store.Group(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteGroup(ctx, g.ID, domain.Now()); err != nil {
		return err
	}
	s.engine.StopGroup(ctx, g.ID)
	s.approvals.CancelPendingInThread(ctx, g.ThreadID)
	s.bus.Publish(events.TypeGroupDeleted, map[string]string{"id": g.ID})
	return nil
}

// BotRemoved takes a deleted bot out of its groups. A group left with
// no member is deleted; one with a single member stays (the user adds
// another to go on).
func (s *Service) BotRemoved(ctx context.Context, botID string) {
	gs, err := s.store.GroupsOfBot(ctx, botID)
	if err != nil {
		return
	}
	for _, g := range gs {
		keep := slices.DeleteFunc(g.MemberIDs, func(m string) bool { return m == botID })
		if len(keep) == 0 {
			_ = s.Delete(ctx, g.ID)
			continue
		}
		g.MemberIDs, g.UpdatedAt = keep, domain.Now()
		if s.store.UpdateGroup(ctx, g) == nil {
			_, _ = s.changed(ctx, g.ID)
		}
	}
}

// Restore brings a deleted group back with its thread. Members that
// were deleted meanwhile are left out; note says so.
func (s *Service) Restore(ctx context.Context, id string) (out domain.Group, note string, err error) {
	g, err := s.store.DeletedGroup(ctx, id)
	if err != nil {
		return g, "", err
	}
	members := []string{}
	for _, m := range g.MemberIDs {
		if _, err := s.store.Bot(ctx, m); err == nil {
			members = append(members, m)
		}
	}
	if len(members) == 0 {
		return g, "", fmt.Errorf("%w: all bots of this group are deleted; restore one of them first", ErrInvalid)
	}
	switch gone := len(g.MemberIDs) - len(members); {
	case gone == 1:
		note = "One of its bots is deleted and not in it any more."
	case gone > 1:
		note = fmt.Sprintf("%d of its bots are deleted and not in it any more.", gone)
	}
	if err := s.store.RestoreGroup(ctx, g.ID, members, domain.Now()); err != nil {
		return g, "", err
	}
	out, err = s.changed(ctx, g.ID)
	return out, note, err
}

// PutBack gives a restored bot its places in groups again. A group
// that was deleted because the bot was its last member comes back too.
func (s *Service) PutBack(ctx context.Context, botID string, places []domain.TrashedMembership) {
	for _, p := range places {
		if p.Emptied {
			if g, err := s.store.DeletedGroup(ctx, p.GroupID); err == nil && slices.Contains(g.MemberIDs, botID) {
				_, _, _ = s.Restore(ctx, p.GroupID)
			}
			continue
		}
		g, err := s.store.Group(ctx, p.GroupID)
		if err != nil || g.Has(botID) || len(g.MemberIDs) >= domain.GroupMaxMembers {
			continue
		}
		g.MemberIDs = slices.Insert(slices.Clone(g.MemberIDs), min(max(p.Index, 0), len(g.MemberIDs)), botID)
		g.UpdatedAt = domain.Now()
		if s.store.UpdateGroup(ctx, g) == nil {
			_, _ = s.changed(ctx, g.ID)
		}
	}
}
