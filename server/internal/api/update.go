package api

import (
	"net/http"

	"acorn/internal/httpx"
)

// Updates of the server from the app.

func (s *Server) updateRoutes() {
	s.device("GET /api/update", s.getUpdate)
	s.device("POST /api/update/check", s.checkUpdate)
	s.device("POST /api/update", s.startUpdate)
	s.device("PUT /api/update", s.putUpdate)
	s.device("DELETE /api/update", s.cancelUpdate)
}

func (s *Server) getUpdate(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, s.Updates.Status(r.Context()))
	return nil
}

func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) error {
	if err := s.Updates.Check(r.Context()); err != nil {
		return err
	}
	return s.getUpdate(w, r)
}

func (s *Server) startUpdate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		// WhenIdle waits until no bot works.
		WhenIdle bool `json:"whenIdle"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Updates.Start(r.Context(), in.WhenIdle); err != nil {
		return err
	}
	httpx.Write(w, 202, s.Updates.Status(r.Context()))
	return nil
}

func (s *Server) cancelUpdate(w http.ResponseWriter, r *http.Request) error {
	if err := s.Updates.Cancel(r.Context()); err != nil {
		return err
	}
	return s.getUpdate(w, r)
}

// putUpdate turns updates at night, and nightly versions, on or off.
func (s *Server) putUpdate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Auto      *bool `json:"auto"`
		Nightlies *bool `json:"nightlies"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Auto == nil && in.Nightlies == nil {
		return invalidErr("auto or nightlies must be true or false")
	}
	if in.Auto != nil {
		if err := s.Updates.SetAuto(r.Context(), *in.Auto); err != nil {
			return err
		}
	}
	if in.Nightlies != nil {
		if err := s.Updates.SetNightlies(r.Context(), *in.Nightlies); err != nil {
			return err
		}
	}
	return s.getUpdate(w, r)
}
