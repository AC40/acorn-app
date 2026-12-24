package api

import (
	"errors"
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// --- groups ---

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) error {
	gs, err := s.Engine.Groups(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, gs)
	return nil
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) error {
	var in domain.GroupInput
	if err := decode(r, &in); err != nil {
		return err
	}
	g, err := s.Engine.CreateGroup(r.Context(), in)
	if err != nil {
		return err
	}
	writeJSON(w, 201, g)
	return nil
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request) error {
	g, err := s.Engine.Group(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "group")
	}
	writeJSON(w, 200, g)
	return nil
}

func (s *Server) patchGroup(w http.ResponseWriter, r *http.Request) error {
	var in domain.GroupInput
	if err := decode(r, &in); err != nil {
		return err
	}
	g, err := s.Engine.UpdateGroup(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "group")
	}
	writeJSON(w, 200, g)
	return nil
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) error {
	if err := s.Engine.DeleteGroup(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "group")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) addGroupMember(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BotID string `json:"botId"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.BotID == "" {
		return invalidErr("botId is missing")
	}
	g, err := s.Engine.AddGroupMember(r.Context(), r.PathValue("id"), in.BotID)
	if err != nil {
		return toNotFound(err, "group")
	}
	writeJSON(w, 200, g)
	return nil
}

func (s *Server) removeGroupMember(w http.ResponseWriter, r *http.Request) error {
	g, err := s.Engine.RemoveGroupMember(r.Context(), r.PathValue("id"), r.PathValue("botId"))
	if err != nil {
		return toNotFound(err, "group")
	}
	writeJSON(w, 200, g)
	return nil
}

// threadOwner is the bot, the group, the background task or the side chat
// whose thread the path names.
type threadOwner struct {
	bot   *domain.Bot
	group *domain.Group
	task  *domain.Task
	side  *domain.SideChat
}

func (o threadOwner) threadID() string {
	if o.group != nil {
		return o.group.ThreadID
	}
	if o.task != nil {
		return o.task.ThreadID
	}
	if o.side != nil {
		return o.side.ThreadID
	}
	return o.bot.ThreadID
}

func (s *Server) threadOwner(r *http.Request) (threadOwner, error) {
	id := r.PathValue("id")
	if b, err := s.Store.BotByThread(r.Context(), id); err == nil {
		return threadOwner{bot: &b}, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return threadOwner{}, err
	}
	if t, err := s.Store.TaskByThread(r.Context(), id); err == nil {
		return threadOwner{task: &t}, nil
	}
	if sd, err := s.Store.SideByThread(r.Context(), id); err == nil {
		return threadOwner{side: &sd.SideChat}, nil
	}
	g, err := s.Store.GroupByThread(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return threadOwner{}, notFoundErr("thread")
	}
	if err != nil {
		return threadOwner{}, err
	}
	return threadOwner{group: &g}, nil
}

// publishOwner sends bot.updated or group.updated after a change of the
// unread count.
func (s *Server) publishOwner(r *http.Request, o threadOwner) {
	if o.task != nil || o.side != nil {
		return // they have no unread count
	}
	if o.group != nil {
		if g, err := s.Engine.Group(r.Context(), o.group.ID); err == nil {
			s.Bus.Publish(events.TypeGroupUpdated, g)
		}
		return
	}
	if nb, err := s.Bots.Get(r.Context(), o.bot.ID); err == nil {
		s.Bus.Publish(events.TypeBotUpdated, nb)
	}
}
