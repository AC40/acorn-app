package api

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/httpx"
)

// Files put in order: move, rename, new folder and zip.

// maxFilePaths is how many files one request may name.
const maxFilePaths = 1000

func fileOpErr(err error) error {
	var taken *files.TakenError
	switch {
	case errors.As(err, &taken):
		msg := fmt.Sprintf("“%s” is already there.", path.Base(taken.Paths[0]))
		if n := len(taken.Paths); n > 1 {
			msg = fmt.Sprintf("%d of these names are already there.", n)
		}
		return httpx.Err(409, "file_exists", msg, "Replace what is there, or keep both.")
	case errors.Is(err, files.ErrOutside):
		return invalidErr("this folder cannot be moved or used here")
	case errors.Is(err, files.ErrBadMove):
		return httpx.Err(400, "invalid_input", "That does not work: "+strings.TrimPrefix(err.Error(), files.ErrBadMove.Error()+": ")+".", "Choose another folder or name.")
	case errors.Is(err, files.ErrZipTooLarge):
		return httpx.Err(413, "too_large", fmt.Sprintf("This is too much for one zip: at most %d GB and %d files.", files.MaxZipBytes>>30, files.MaxZipFiles),
			"Choose fewer files.")
	}
	return fileErr(err)
}

func (s *Server) moveFiles(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Moves   []files.Move  `json:"moves"`
		ToRoot  string        `json:"toRoot"`
		OnTaken files.OnTaken `json:"onTaken"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.Moves) == 0 || len(in.Moves) > maxFilePaths {
		return invalidErr(fmt.Sprintf("moves must name 1 to %d files", maxFilePaths))
	}
	if !in.OnTaken.Valid() {
		return invalidErr("onTaken must be replace or keep")
	}
	root, err := s.root(r)
	if err != nil {
		return err
	}
	dst := root
	if in.ToRoot != "" {
		if dst, err = s.rootNamed(r.Context(), in.ToRoot); err != nil {
			return err
		}
	}
	done, err := root.MoveAll(dst, in.Moves, in.OnTaken)
	if err != nil {
		return fileOpErr(err)
	}
	httpx.Write(w, 200, map[string]any{"moved": domain.NonNil(done)})
	return nil
}

func (s *Server) newFolder(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Path string `json:"path"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	root, err := s.root(r)
	if err != nil {
		return err
	}
	e, err := root.NewFolder(in.Path)
	if err != nil {
		return fileOpErr(err)
	}
	httpx.Write(w, 201, e)
	return nil
}

func (s *Server) zipFiles(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	paths := r.URL.Query()["path"]
	if len(paths) == 0 || len(paths) > maxFilePaths {
		return invalidErr(fmt.Sprintf("path must name 1 to %d files", maxFilePaths))
	}
	z, err := root.Zip(r.Context(), paths, files.MaxZipBytes, files.MaxZipFiles)
	if err != nil {
		return fileOpErr(err)
	}
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": z.Name}))
	h.Set("Cache-Control", "no-store")
	if err := z.Write(r.Context(), w); err != nil {
		// The answer has begun: only a broken connection says that the zip
		// is not whole.
		s.Log.Warn("files: zip stopped", "err", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}
