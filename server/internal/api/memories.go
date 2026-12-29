package api

import (
	"net/http"

	"acorn/internal/httpx"
)

func (s *Server) memoryRoutes() {
	s.device("GET /api/bots/{id}/memory", s.memoryFolder)
	s.device("POST /api/bots/{id}/memory/notes", s.teach)
	s.device("GET /api/memory-files/search", s.searchMemoryFiles)
	s.device("PATCH /api/memory-files/{id}", s.patchMemoryFile)
	s.device("DELETE /api/memory-files/{id}", s.deleteMemoryFile)
	s.device("POST /api/memory-imports", s.readMemoryImport)
	s.device("POST /api/memory-imports/save", s.saveMemoryImport)
}

func (s *Server) memoryFolder(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	folder, err := s.Memory.Folder(r.Context(), b.ID)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, folder)
	return nil
}

func (s *Server) teach(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	f, err := s.Memory.Teach(r.Context(), b.ID, in.Text)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, f)
	return nil
}

func (s *Server) patchMemoryFile(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Content *string `json:"content"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Content == nil {
		return invalidErr("content is missing")
	}
	f, err := s.Memory.UserWrites(r.Context(), r.PathValue("id"), *in.Content)
	if err != nil {
		return toNotFound(err, "memory file")
	}
	httpx.Write(w, 200, f)
	return nil
}

func (s *Server) deleteMemoryFile(w http.ResponseWriter, r *http.Request) error {
	if err := s.Memory.UserDeletes(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "memory file")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) searchMemoryFiles(w http.ResponseWriter, r *http.Request) error {
	limit, err := foundLimit(r)
	if err != nil {
		return err
	}
	files, more, err := s.Memory.Search(r.Context(), r.URL.Query().Get("q"), limit)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"files": files, "hasMore": more})
	return nil
}
