package api

import (
	"errors"
	"net/http"

	"acorn/internal/linkpreview"
)

func (s *Server) linkRoutes() {
	s.device("GET /api/link-previews", s.linkPreview)
	s.device("GET /api/link-previews/{key}/icon", s.linkIcon)
	s.device("GET /api/link-previews/settings", s.linkSettings)
	s.device("PUT /api/link-previews/settings", s.putLinkSettings)
}

var errNoPreview = errf(404, "no_preview", "This link has no preview.", "Open the link to see the page.")

func (s *Server) linkPreview(w http.ResponseWriter, r *http.Request) error {
	if s.Links == nil {
		return errNoPreview
	}
	p, err := s.Links.Get(r.Context(), r.URL.Query().Get("url"))
	if errors.Is(err, linkpreview.ErrOff) {
		return errf(404, "previews_off", "Link previews are turned off.", "Turn them on in Settings › Appearance.")
	}
	if err != nil {
		return errNoPreview
	}
	writeJSON(w, 200, p)
	return nil
}

func (s *Server) linkIcon(w http.ResponseWriter, r *http.Request) error {
	if s.Links == nil {
		return errNoPreview
	}
	data, ctype, ok := s.Links.Icon(r.PathValue("key"))
	if !ok {
		return errNoPreview
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
	return nil
}

type linkSettings struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) linkSettings(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, linkSettings{Enabled: s.Links != nil && s.Links.Enabled(r.Context())})
	return nil
}

func (s *Server) putLinkSettings(w http.ResponseWriter, r *http.Request) error {
	if s.Links == nil {
		return errNoPreview
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Enabled == nil {
		return invalidErr("say whether link previews are on")
	}
	if err := s.Links.SetEnabled(r.Context(), *in.Enabled); err != nil {
		return err
	}
	writeJSON(w, 200, linkSettings{Enabled: *in.Enabled})
	return nil
}
