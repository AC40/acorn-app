package api

import (
	"net/http"

	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/httpx"
	"acorn/internal/secrets"
)

func (s *Server) internalRoutes() {
	s.bot("GET /api/internal/secrets", s.internalSecrets)
	s.bot("POST /api/internal/secrets/resolve", s.resolveSecrets)
	s.bot("POST /api/internal/tools/check", s.checkTool)
}

func (s *Server) internalSecrets(w http.ResponseWriter, r *http.Request) error {
	bot, err := s.Store.Bot(r.Context(), auth.BotFrom(r.Context()))
	if err != nil {
		return toNotFound(err, "bot")
	}
	xs, err := s.vault().For(r.Context(), bot)
	if err != nil {
		return err
	}
	out := []map[string]string{}
	for _, x := range xs {
		out = append(out, map[string]string{"name": x.Name, "label": x.Label, "description": x.Description})
	}
	httpx.Write(w, 200, out)
	return nil
}

// callingSession names the session the token of a call belongs to.
func callingSession(r *http.Request) domain.Session {
	s, _ := r.Context().Value(sessionKey).(domain.Session)
	return s
}

// checkTool answers an agent that asks before it uses one of its own tools
// (acorn hook). It waits as long as the user needs.
func (s *Server) checkTool(w http.ResponseWriter, r *http.Request) error {
	var in engine.ToolCheck
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Tool == "" {
		return invalidErr("tool is empty")
	}
	ok, reason := s.Engine.CheckTool(r.Context(), callingSession(r), in)
	httpx.Write(w, 200, map[string]any{"allowed": ok, "reason": reason})
	return nil
}

func (s *Server) resolveSecrets(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Names   []string `json:"names"`
		Command string   `json:"command"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, session := r.Context(), callingSession(r)
	use := secrets.Use{Session: session, TurnID: s.Engine.CurrentTurn(session), Names: in.Names, Command: in.Command}
	if id := session.TaskID(); id != "" {
		// A command in the background has no turn; its thread says who asks.
		if t, err := s.Store.Task(ctx, id); err == nil {
			use.ThreadID = t.ThreadID
		}
	}
	values, err := s.vault().Resolve(ctx, use)
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, map[string]any{"values": values})
	return nil
}
