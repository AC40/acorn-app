package engine

import (
	"context"
	"fmt"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/events"
)

// RestoreGroup brings a deleted group back with its thread. Members that
// were deleted meanwhile are left out; note says so.
func (e *Engine) RestoreGroup(ctx context.Context, id string) (out domain.Group, note string, err error) {
	g, err := e.Store.DeletedGroup(ctx, id)
	if err != nil {
		return g, "", err
	}
	members := []string{}
	for _, m := range g.MemberIDs {
		if _, err := e.Store.Bot(ctx, m); err == nil {
			members = append(members, m)
		}
	}
	if len(members) == 0 {
		return g, "", fmt.Errorf("%w: all bots of this group are deleted; restore one of them first", ErrBadGroup)
	}
	switch gone := len(g.MemberIDs) - len(members); {
	case gone == 1:
		note = "One of its bots is deleted and not in it any more."
	case gone > 1:
		note = fmt.Sprintf("%d of its bots are deleted and not in it any more.", gone)
	}
	if err := e.Store.RestoreGroup(ctx, g.ID, members, domain.Now()); err != nil {
		return g, "", err
	}
	out, err = e.Group(ctx, g.ID)
	if err == nil {
		e.Bus.Publish(events.TypeGroupUpdated, out)
	}
	return out, note, err
}

// PutBackInGroups gives a restored bot its places in groups again. A group
// that was deleted because the bot was its last member comes back too.
func (e *Engine) PutBackInGroups(ctx context.Context, botID string, places []domain.TrashedMembership) {
	for _, p := range places {
		if p.Emptied {
			if g, err := e.Store.DeletedGroup(ctx, p.GroupID); err == nil && slices.Contains(g.MemberIDs, botID) {
				_, _, _ = e.RestoreGroup(ctx, p.GroupID)
			}
			continue
		}
		g, err := e.Store.Group(ctx, p.GroupID)
		if err != nil || isMember(g, botID) || len(g.MemberIDs) >= domain.GroupMaxMembers {
			continue
		}
		g.MemberIDs = slices.Insert(slices.Clone(g.MemberIDs), min(max(p.Index, 0), len(g.MemberIDs)), botID)
		g.UpdatedAt = domain.Now()
		if e.Store.UpdateGroup(ctx, g) != nil {
			continue
		}
		if out, err := e.Group(ctx, g.ID); err == nil {
			e.Bus.Publish(events.TypeGroupUpdated, out)
		}
	}
}
