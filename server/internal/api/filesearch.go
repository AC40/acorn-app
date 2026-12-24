package api

import (
	"context"
	"net/http"
	"os"
	"strconv"

	"acorn/internal/files"
)

func (s *Server) searchFiles(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	if root.Dir == s.Files.SharedDir() {
		_ = os.MkdirAll(root.Dir, 0o755)
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	ctx, cancel := context.WithTimeout(r.Context(), files.SearchTime)
	defer cancel()
	res, err := root.Search(ctx, files.SearchQuery{Text: q.Get("q"), Contents: q.Get("contents") == "true", Path: q.Get("path"), Limit: limit})
	if err != nil {
		return fileErr(err)
	}
	writeJSON(w, 200, res)
	return nil
}
