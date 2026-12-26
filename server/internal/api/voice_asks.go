package api

import (
	"context"
	"net/http"

	"acorn/internal/httpx"
	"acorn/internal/voice"
)

// Approvals in a call (see voice/asks.go).

func (s *Server) voiceWorkerAsks(w http.ResponseWriter, r *http.Request) error {
	return s.voiceStream(w, r, func(ctx context.Context, id, _ string, emit func(voice.TurnEvent) error) error {
		return s.Voice.WatchAsks(ctx, id, emit)
	})
}

func (s *Server) voiceWorkerNextAsk(w http.ResponseWriter, r *http.Request) error {
	ask, n, err := s.Voice.NextAsk(r.Context(), r.PathValue("id"), r.URL.Query().Get("again") == "1")
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"ask": ask, "count": n})
	return nil
}

func (s *Server) voiceWorkerAnswer(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text  string      `json:"text"`
		While voice.While `json:"while"`
		// Strange: it did not sound like the user.
		Strange bool `json:"strange"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.Voice.Answered(r.Context(), r.PathValue("id"), r.PathValue("ask"), in.Text, in.While, in.Strange)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}

func (s *Server) voiceWorkerCommit(w http.ResponseWriter, r *http.Request) error {
	out, err := s.Voice.CommitAsk(r.Context(), r.PathValue("id"), r.PathValue("ask"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}

func (s *Server) voiceWorkerLeave(w http.ResponseWriter, r *http.Request) error {
	if err := s.Voice.LeaveAsk(r.PathValue("id"), r.PathValue("ask")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
