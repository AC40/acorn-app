package api

import (
	"net/http"

	"acorn/internal/domain"
)

type foundFile struct {
	// Path is the path as it was asked for.
	Path string           `json:"path"`
	Root string           `json:"root"`
	File domain.FileEntry `json:"file"`
	Line int              `json:"line,omitempty"`
}

// findFiles tells which paths in a bot's text are files the user can open.
func (s *Server) findFiles(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BotID string   `json:"botId"`
		Paths []string `json:"paths"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.Paths) > 200 {
		return invalidErr("at most 200 paths")
	}
	b, err := s.Store.Bot(r.Context(), in.BotID)
	if err != nil {
		return notFoundErr("bot")
	}
	out := []foundFile{}
	ids := map[string]string{b.Handle: b.ID, "": ""}
	for _, p := range in.Paths {
		f, ok := s.Files.Find(b.Handle, p)
		if !ok {
			continue
		}
		id, known := ids[f.Handle]
		if !known {
			if other, err := s.Store.Bot(r.Context(), f.Handle); err == nil {
				id = other.ID
			}
			ids[f.Handle] = id
		}
		root := "shared"
		if f.Handle != "" {
			if id == "" {
				continue // a deleted bot's folder
			}
			root = "bot:" + id
		}
		out = append(out, foundFile{Path: p, Root: root, File: f.File, Line: f.Line})
	}
	writeJSON(w, 200, map[string]any{"files": out})
	return nil
}
