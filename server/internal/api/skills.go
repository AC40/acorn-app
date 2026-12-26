package api

import (
	"net/http"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/skills"
)

func (s *Server) skillRoutes() {
	s.device("GET /api/skills", s.listSkills)
	s.device("POST /api/skills", s.createSkill)
	s.device("GET /api/skills/{name}", s.getSkill)
	s.device("PUT /api/skills/{name}", s.putSkill)
	s.device("DELETE /api/skills/{name}", s.deleteSkill)
	s.device("GET /api/bots/{id}/commands", s.botCommands)
	s.device("GET /api/skills/{name}/file", s.skillFile)
	s.device("POST /api/skills/{name}/check-update", s.checkSkillUpdate)
	s.device("POST /api/skill-imports", s.openSkillImport)
	s.device("GET /api/skill-imports/{id}/file", s.skillImportFile)
	s.device("POST /api/skill-imports/{id}/install", s.installSkillImport)
	s.device("DELETE /api/skill-imports/{id}", s.closeSkillImport)
}

func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Skills.List(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, list)
	return nil
}

func (s *Server) getSkill(w http.ResponseWriter, r *http.Request) error {
	sk, err := s.Skills.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	b, err := s.Skills.Bundle(r.Context(), sk.Name)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, struct {
		skills.WithContent
		Files []skills.File `json:"files"`
	}{sk, domain.NonNil(b.Files)})
	return nil
}

func (s *Server) createSkill(w http.ResponseWriter, r *http.Request) error {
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
		var err error
		if content, err = s.Skills.Fetch(r.Context(), in.URL); err != nil {
			return err
		}
	case strings.TrimSpace(in.Content) == "":
		return invalidErr("send the SKILL.md as content, or a url to download it from")
	}
	sk, err := s.Skills.Create(r.Context(), content, skills.SourceUser)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, sk)
	return nil
}

func (s *Server) putSkill(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Content string `json:"content"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	sk, err := s.Skills.Replace(r.Context(), r.PathValue("name"), in.Content)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, sk)
	return nil
}

func (s *Server) deleteSkill(w http.ResponseWriter, r *http.Request) error {
	if err := s.Skills.Delete(r.Context(), r.PathValue("name")); err != nil {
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
	httpx.Write(w, 200, s.Engine.Commands(r.Context(), b))
	return nil
}
