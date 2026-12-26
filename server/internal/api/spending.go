package api

import (
	"net/http"

	"acorn/internal/httpx"
	"acorn/internal/usage"
)

// getSpending: GET /api/usage/spending
func (s *Server) getSpending(w http.ResponseWriter, r *http.Request) error {
	x, err := s.Usage.Spending(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, x)
	return nil
}

// patchSpending: PATCH /api/usage/spending {botId?, limitUsd?, useFallback?}
func (s *Server) patchSpending(w http.ResponseWriter, r *http.Request) error {
	var in usage.SpendingPatch
	if err := decode(r, &in); err != nil {
		return err
	}
	var err error
	if in.BotID, err = s.botID(r.Context(), in.BotID); err != nil {
		return err
	}
	if err := s.Usage.SetSpending(r.Context(), in); err != nil {
		return err
	}
	return s.getSpending(w, r)
}
