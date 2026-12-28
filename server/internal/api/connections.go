package api

import (
	"context"
	"net/http"
	"net/url"

	"acorn/internal/connections"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
)

func (s *Server) connectionRoutes() {
	s.mux.HandleFunc("GET /oauth/callback", func(w http.ResponseWriter, r *http.Request) { s.Connections.OAuthCallback(w, r) })
	s.device("POST /api/items/{id}/sign-in/dismiss", s.dismissSignIn)
	s.device("GET /api/connections", s.listConnections)
	s.device("POST /api/connections", s.createConnection)
	s.device("PATCH /api/connections/{id}", s.patchConnection)
	s.device("DELETE /api/connections/{id}", s.deleteConnection)
	s.device("POST /api/connections/{id}/test", s.testConnection)
	s.device("POST /api/connections/{id}/oauth/start", s.startOAuth)
	s.device("POST /api/connections/oauth/finish", s.finishOAuth)
	s.device("GET /api/connection-catalog", s.catalog)
}

type ConnectionService interface {
	connections.Live
	TestConnection(ctx context.Context, connectionID string) (domain.Connection, error)
	StartOAuth(ctx context.Context, connectionID, loopback, returnURL string) (connections.OAuthStart, error)
	FinishOAuth(ctx context.Context, answer url.Values) (string, error)
	OAuthCallback(w http.ResponseWriter, r *http.Request)
	Catalog(ctx context.Context) ([]domain.ConnectionTemplate, error)
	DismissSignIn(ctx context.Context, itemID string) (domain.Item, error)
}

func (s *Server) records() connections.Records {
	return connections.Records{Store: s.Store, Bus: s.Bus, Live: s.Connections}
}

func (s *Server) listConnections(w http.ResponseWriter, r *http.Request) error {
	cs, err := s.Store.Connections(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, cs)
	return nil
}

func (s *Server) createConnection(w http.ResponseWriter, r *http.Request) error {
	var in domain.ConnectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := s.records().Create(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, c)
	return nil
}

func (s *Server) patchConnection(w http.ResponseWriter, r *http.Request) error {
	c, err := s.records().Update(r.Context(), r.PathValue("id"), func(in *domain.ConnectionInput) error { return decode(r, in) })
	if err != nil {
		return toNotFound(err, "connection")
	}
	httpx.Write(w, 200, c)
	return nil
}

func (s *Server) deleteConnection(w http.ResponseWriter, r *http.Request) error {
	if err := s.records().Delete(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "connection")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) testConnection(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Store.Connection(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "connection")
	}
	c, err := s.Connections.TestConnection(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	s.Bus.Publish(events.TypeConnection, c)
	httpx.Write(w, 200, c)
	return nil
}

func oauthReturnURL(redirect, connID string) string {
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "acorn" || u.Host != "oauth-done" {
		return ""
	}
	return "acorn://oauth-done?connection=" + url.QueryEscape(connID)
}

func (s *Server) startOAuth(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Store.Connection(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "connection")
	}
	var body struct {
		Redirect string `json:"redirect"`
		Loopback string `json:"loopback"`
	}
	if err := decodeOptional(r, &body); err != nil {
		return err
	}
	start, err := s.Connections.StartOAuth(r.Context(), r.PathValue("id"), body.Loopback, oauthReturnURL(body.Redirect, r.PathValue("id")))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, start)
	return nil
}

func (s *Server) finishOAuth(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		State            string `json:"state"`
		Code             string `json:"code"`
		Iss              string `json:"iss"`
		Error            string `json:"error"`
		ErrorDescription string `json:"errorDescription"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	q := url.Values{}
	for k, v := range map[string]string{"state": body.State, "code": body.Code, "iss": body.Iss, "error": body.Error, "error_description": body.ErrorDescription} {
		if v != "" {
			q.Set(k, v)
		}
	}
	id, err := s.Connections.FinishOAuth(r.Context(), q)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]string{"connectionId": id})
	return nil
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request) error {
	c, err := s.Connections.Catalog(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, domain.NonNil(c))
	return nil
}

func (s *Server) dismissSignIn(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Connections.DismissSignIn(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "sign-in card")
	}
	httpx.Write(w, 200, it)
	return nil
}
