package api

import (
	"mime"
	"net/http"

	"acorn/internal/httpx"
	"acorn/internal/skills"
)

// Skills with all their files, from a repository, an address or a zip: first
// a look at what is in it, then the user's choice is installed.

func (s *Server) openSkillImport(w http.ResponseWriter, r *http.Request) error {
	var found skills.Found
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct == "application/zip" {
		data, err := readBody(r, skills.MaxArchive)
		if err != nil {
			return tooLarge(err, httpx.Err(413, "too_large", "This file is too large for skills.", "Import the skill folder alone."))
		}
		found, err = skills.FromZip(r.Context(), data)
		if err != nil {
			return err
		}
	} else {
		var in struct {
			URL string `json:"url"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		var err error
		if found, err = s.Skills.FromAddress(r.Context(), in.URL); err != nil {
			return err
		}
	}
	out, err := s.Skills.Offer(r.Context(), found)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, out)
	return nil
}

func (s *Server) skillImportFile(w http.ResponseWriter, r *http.Request) error {
	t, err := s.Skills.ImportFile(r.Context(), r.PathValue("id"), r.URL.Query().Get("skill"), r.URL.Query().Get("path"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, t)
	return nil
}

func (s *Server) installSkillImport(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Skills  []string `json:"skills"`
		Replace []string `json:"replace"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	list, err := s.Skills.InstallImport(r.Context(), r.PathValue("id"), in.Skills, in.Replace)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, list)
	return nil
}

func (s *Server) closeSkillImport(w http.ResponseWriter, r *http.Request) error {
	s.Skills.Forget(r.PathValue("id"))
	w.WriteHeader(204)
	return nil
}

func (s *Server) skillFile(w http.ResponseWriter, r *http.Request) error {
	t, err := s.Skills.ReadFile(r.Context(), r.PathValue("name"), r.URL.Query().Get("path"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, t)
	return nil
}

func (s *Server) checkSkillUpdate(w http.ResponseWriter, r *http.Request) error {
	out, err := s.Skills.CheckUpdate(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}
