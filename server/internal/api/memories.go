package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/memory"
)

func (s *Server) memoryRoutes() {
	s.device("GET /api/bots/{id}/memories", s.listMemories)
	s.device("POST /api/bots/{id}/memories", s.createMemory)
	s.device("GET /api/memories/recent", s.recentMemories)
	s.device("GET /api/memories/search", s.searchMemories)
	s.device("POST /api/bots/{id}/forget", s.forgetEverywhere)
	s.device("PATCH /api/memories/{id}", s.patchMemory)
	s.device("DELETE /api/memories/{id}", s.deleteMemory)
	s.device("GET /api/bots/{id}/memory-reach", s.memoryReach)
	s.device("POST /api/memory-imports", s.readMemoryImport)
	s.device("POST /api/memory-imports/save", s.saveMemoryImport)
}

func (s *Server) listMemories(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	ms, err := s.Memory.List(r.Context(), b.ID, r.URL.Query().Get("q"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, ms)
	return nil
}

func (s *Server) createMemory(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	var in struct {
		Content string            `json:"content"`
		Kind    domain.MemoryKind `json:"kind"`
		Shared  bool              `json:"shared"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	owner := b.ID
	if in.Shared {
		owner = ""
	}
	m, err := s.Memory.Save(r.Context(), owner, in.Kind, in.Content, domain.SourceUser)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, m)
	return nil
}

func (s *Server) patchMemory(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Content *string            `json:"content"`
		Pinned  *bool              `json:"pinned"`
		Kind    *domain.MemoryKind `json:"kind"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	m, err := s.Memory.Update(r.Context(), r.PathValue("id"), in.Content, in.Pinned, in.Kind)
	if err != nil {
		return toNotFound(err, "memory")
	}
	httpx.Write(w, 200, m)
	return nil
}

func (s *Server) deleteMemory(w http.ResponseWriter, r *http.Request) error {
	if err := s.Memory.UserForgets(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "memory")
	}
	s.Bus.Publish(events.TypeDeletedChanged, struct{}{})
	w.WriteHeader(204)
	return nil
}

func (s *Server) memoryReach(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	reach, err := s.Memory.Reach(r.Context(), b.ID)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, reach)
	return nil
}

// recentMemories is "what was learned lately".
func (s *Server) recentMemories(w http.ResponseWriter, r *http.Request) error {
	days, err := queryInt(r, "days", 7, 1)
	if err != nil {
		return err
	}
	limit, err := queryInt(r, "limit", 100, 1)
	if err != nil {
		return err
	}
	if days > 366 || limit > 500 {
		return invalidErr("days may be at most 366 and limit at most 500")
	}
	botID, err := s.botID(r.Context(), r.URL.Query().Get("botId"))
	if err != nil {
		return err
	}
	l, err := s.Memory.Learned(r.Context(), botID, domain.Now().Add(-time.Duration(days)*24*time.Hour), limit)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, l)
	return nil
}

// searchMemories looks in the memories of all bots.
func (s *Server) searchMemories(w http.ResponseWriter, r *http.Request) error {
	limit, err := foundLimit(r)
	if err != nil {
		return err
	}
	found, err := s.Store.FindMemories(r.Context(), r.URL.Query().Get("q"), limit+1)
	if err != nil {
		return err
	}
	more := len(found) > limit
	if more {
		found = found[:limit]
	}
	httpx.Write(w, 200, map[string]any{"memories": found, "hasMore": more})
	return nil
}

// forgetEverywhere is the user's own "forget this", without a turn of the bot.
func (s *Server) forgetEverywhere(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	b, err := s.Store.Bot(ctx, r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	var in struct {
		Words []string `json:"words"`
		Sure  bool     `json:"sure"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	got, err := s.Memory.ForgetEverywhere(ctx, memory.Forget{BotID: b.ID, Words: in.Words, Sure: in.Sure})
	switch {
	case errors.Is(err, memory.ErrTooCommon):
		return httpx.Err(409, "too_common", err.Error(), "")
	case errors.Is(err, memory.ErrWords):
		return invalidErr(err.Error())
	case err != nil:
		return err
	}
	res := s.Files.ScrubHome(b.Handle, in.Sure, got.Clean)
	s.Engine.EndSessions(context.WithoutCancel(ctx), b.ID, func() { s.Files.ScrubSessions(b.Handle, got.Clean) })
	s.Bus.Publish(events.TypeDeletedChanged, struct{}{})
	httpx.Write(w, 200, map[string]any{"memories": domain.NonNil(got.Notes), "work": got.Work, "messages": got.Messages,
		"files": domain.NonNil(res.Changed), "filesLeft": domain.NonNil(res.Left), "otherBots": domain.NonNil(got.Others)})
	return nil
}
