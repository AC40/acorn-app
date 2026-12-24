package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/memory"
)

// recentMemories is "what was learned lately".
func (s *Server) recentMemories(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	number := func(name string, def, most int) (int, error) {
		if q.Get(name) == "" {
			return def, nil
		}
		n, err := strconv.Atoi(q.Get(name))
		if err != nil || n < 1 || n > most {
			return 0, invalidErr(name + " must be a number from 1 to " + strconv.Itoa(most))
		}
		return n, nil
	}
	days, err := number("days", 7, 366)
	if err != nil {
		return err
	}
	limit, err := number("limit", 100, 500)
	if err != nil {
		return err
	}
	botID := q.Get("botId")
	if botID != "" {
		b, err := s.Store.Bot(r.Context(), botID)
		if err != nil {
			return toNotFound(err, "bot")
		}
		botID = b.ID
	}
	l, err := s.Memory.Learned(r.Context(), botID, domain.Now().Add(-time.Duration(days)*24*time.Hour), limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, l)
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
		return &Error{Status: 409, Code: "too_common", Message: err.Error()}
	case errors.Is(err, memory.ErrWords):
		return invalidErr(err.Error())
	case err != nil:
		return err
	}
	changed, left := s.Files.ScrubHome(b.Handle, in.Sure, got.Clean)
	s.Engine.EndSessions(context.WithoutCancel(ctx), b.ID, func() { s.Files.ScrubSessions(b.Handle, got.Clean) })
	s.Bus.Publish(events.TypeDeletedChanged, struct{}{})
	writeJSON(w, 200, map[string]any{"memories": domain.NonNil(got.Notes), "work": got.Work, "messages": got.Messages,
		"files": domain.NonNil(changed), "filesLeft": domain.NonNil(left), "otherBots": domain.NonNil(got.Others)})
	return nil
}
