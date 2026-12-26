package api

import (
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/secrets"
)

func (s *Server) secretRoutes() {
	s.device("POST /api/approvals/{id}/secret", s.saveRequestedSecret)
	s.device("GET /api/secrets", s.listSecrets)
	s.device("POST /api/secrets", s.createSecret)
	s.device("PATCH /api/secrets/{id}", s.patchSecret)
	s.device("DELETE /api/secrets/{id}", s.deleteSecret)
	s.device("PUT /api/access", s.setAccess)
}

func (s *Server) vault() secrets.Service {
	return secrets.Service{Store: s.Store, Bots: s.Bots, Approvals: s.Approvals}
}

func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request) error {
	xs, err := s.Store.Secrets(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, xs)
	return nil
}

func (s *Server) createSecret(w http.ResponseWriter, r *http.Request) error {
	var in domain.SecretInput
	if err := decode(r, &in); err != nil {
		return err
	}
	x, err := s.vault().Create(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, x)
	return nil
}

func (s *Server) patchSecret(w http.ResponseWriter, r *http.Request) error {
	var in domain.SecretInput
	if err := decode(r, &in); err != nil {
		return err
	}
	x, err := s.vault().Update(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "secret")
	}
	httpx.Write(w, 200, x)
	return nil
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) error {
	x, err := s.Store.Secret(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "secret")
	}
	if err := s.Trash.DeleteSecret(r.Context(), x.ID); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// saveRequestedSecret answers a secret_request.
func (s *Server) saveRequestedSecret(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Value   string `json:"value"`
		AllBots bool   `json:"allBots"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ar, err := s.vault().Answer(r.Context(), r.PathValue("id"), in.Value, in.AllBots, decidedBy(r))
	if err != nil {
		return toNotFound(err, "approval")
	}
	httpx.Write(w, 200, ar)
	return nil
}
