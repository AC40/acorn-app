package api

import (
	"net/http"
	"strings"

	"acorn/internal/skills"
)

// --- skills ---

func (s *Server) skillsLib() (*skills.Library, error) {
	if s.Skills == nil {
		return nil, ErrNotConfigured
	}
	return s.Skills, nil
}

func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) error {
	lib, err := s.skillsLib()
	if err != nil {
		return err
	}
	list, err := lib.List(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, list)
	return nil
}

func (s *Server) getSkill(w http.ResponseWriter, r *http.Request) error {
	lib, err := s.skillsLib()
	if err != nil {
		return err
	}
	sk, err := lib.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, sk)
	return nil
}

func (s *Server) createSkill(w http.ResponseWriter, r *http.Request) error {
	lib, err := s.skillsLib()
	if err != nil {
		return err
	}
	var in struct {
		Content string `json:"content"`
		URL     string `json:"url"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	content := in.Content
	switch {
	case strings.TrimSpace(in.Content) != "" && strings.TrimSpace(in.URL) != "":
		return invalidErr("send either content or url, not both")
	case strings.TrimSpace(in.URL) != "":
		if content, err = lib.Fetch(r.Context(), in.URL); err != nil {
			return err
		}
	case strings.TrimSpace(in.Content) == "":
		return invalidErr("send the SKILL.md as content, or a url to download it from")
	}
	sk, err := lib.Create(r.Context(), content, skills.SourceUser)
	if err != nil {
		return err
	}
	writeJSON(w, 201, sk)
	return nil
}

func (s *Server) putSkill(w http.ResponseWriter, r *http.Request) error {
	lib, err := s.skillsLib()
	if err != nil {
		return err
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	sk, err := lib.Replace(r.Context(), r.PathValue("name"), in.Content)
	if err != nil {
		return err
	}
	writeJSON(w, 200, sk)
	return nil
}

func (s *Server) deleteSkill(w http.ResponseWriter, r *http.Request) error {
	lib, err := s.skillsLib()
	if err != nil {
		return err
	}
	if err := lib.Delete(r.Context(), r.PathValue("name")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// --- agent commands ---

func (s *Server) botCommands(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Bots.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 200, s.Engine.Commands(r.Context(), b))
	return nil
}
