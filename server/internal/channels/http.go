package channels

import (
	"net/http"

	"acorn/internal/httpx"
)

var errNotFound = httpx.Err(404, "not_found", "This channel does not exist.", "Reload the list of channels.")

// Handler serves /api/channels (mount it with device auth).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, h httpx.HandlerFunc) { mux.Handle(pattern, h) }
	handle("GET /api/channels", func(w http.ResponseWriter, r *http.Request) error {
		httpx.Write(w, 200, s.List())
		return nil
	})
	handle("POST /api/channels", func(w http.ResponseWriter, r *http.Request) error {
		var in Input
		if err := httpx.DecodeOptional(r, &in); err != nil {
			return err
		}
		c, err := s.Create(r.Context(), in)
		if err != nil {
			return err
		}
		httpx.Write(w, 201, c)
		return nil
	})
	handle("GET /api/channels/slack-manifest", func(w http.ResponseWriter, r *http.Request) error {
		httpx.Write(w, 200, slackManifest(s.botName(r.Context(), r.URL.Query().Get("botId"))))
		return nil
	})
	handle("GET /api/channels/{id}", func(w http.ResponseWriter, r *http.Request) error {
		c, ok := s.View(r.PathValue("id"))
		if !ok {
			return errNotFound
		}
		httpx.Write(w, 200, c)
		return nil
	})
	handle("PATCH /api/channels/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in Input
		if err := httpx.DecodeOptional(r, &in); err != nil {
			return err
		}
		c, err := s.Patch(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		httpx.Write(w, 200, c)
		return nil
	})
	handle("DELETE /api/channels/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Delete(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
	handle("POST /api/channels/{id}/link", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.NewLink(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		httpx.Write(w, 200, c)
		return nil
	})
	handle("DELETE /api/channels/{id}/chats/{chatId}", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.Unlink(r.Context(), r.PathValue("id"), r.PathValue("chatId"))
		if err != nil {
			return err
		}
		httpx.Write(w, 200, c)
		return nil
	})
	handle("POST /api/channels/{id}/test", func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.Test(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		httpx.Write(w, 200, res)
		return nil
	})
	handle("POST /api/channels/{id}/signin", func(w http.ResponseWriter, r *http.Request) error {
		var in EmailInput
		if err := httpx.DecodeOptional(r, &in); err != nil {
			return err
		}
		c, err := s.Patch(r.Context(), r.PathValue("id"), Input{Email: &in})
		if err != nil {
			return err
		}
		httpx.Write(w, 200, c)
		return nil
	})
	return mux
}
