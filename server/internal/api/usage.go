package api

import (
	"net/http"

	"acorn/internal/httpx"
	"acorn/internal/usage"
)

func (s *Server) usageRoutes() {
	s.device("GET /api/usage", s.getUsage)
	s.device("GET /api/usage/limits", s.getLimits)
	s.device("GET /api/usage/prices", s.getPrices)
	s.device("PUT /api/usage/prices", s.putPrices)
	s.device("GET /api/usage/spending", s.getSpending)
	s.device("PATCH /api/usage/spending", s.patchSpending)
}

// getUsage: GET /api/usage?range=today|7d|30d|month&botId=
func (s *Server) getUsage(w http.ResponseWriter, r *http.Request) error {
	botID, err := s.botID(r.Context(), r.URL.Query().Get("botId"))
	if err != nil {
		return err
	}
	rep, err := s.Usage.Report(r.Context(), usage.Query{Range: r.URL.Query().Get("range"), BotID: botID})
	if err != nil {
		return err
	}
	httpx.Write(w, 200, rep)
	return nil
}

// getLimits: GET /api/usage/limits?refresh=1
func (s *Server) getLimits(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, map[string]any{"providers": s.Limits.All(r.Context(), r.URL.Query().Get("refresh") == "1")})
	return nil
}
