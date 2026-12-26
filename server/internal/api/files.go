package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/files"
	"acorn/internal/httpx"
)

func (s *Server) fileRoutes() {
	s.device("POST /api/uploads", s.upload)
	s.device("GET /api/uploads/{id}", s.getUpload)
	s.device("GET /api/files", s.listFiles)
	s.device("GET /api/files/content", s.readFile)
	s.device("POST /api/files/find", s.findFiles)
	s.device("PUT /api/files/content", s.writeFile)
	s.device("DELETE /api/files", s.deleteFile)
	s.device("GET /api/files/search", s.searchFiles)
	s.device("POST /api/files/move", s.moveFiles)
	s.device("POST /api/files/folder", s.newFolder)
	s.device("GET /api/files/zip", s.zipFiles)
}

func (s *Server) root(r *http.Request) (files.Root, error) {
	return s.rootNamed(r.Context(), r.URL.Query().Get("root"))
}

func (s *Server) rootNamed(ctx context.Context, ref string) (files.Root, error) {
	switch {
	case ref == "shared":
		return s.Files.SharedRoot(), os.MkdirAll(s.Files.SharedDir(), 0o755)
	case strings.HasPrefix(ref, "bot:"):
		b, err := s.Store.Bot(ctx, strings.TrimPrefix(ref, "bot:"))
		if err != nil {
			return files.Root{}, toNotFound(err, "bot")
		}
		if _, err := s.Files.EnsureHome(b.Handle); err != nil {
			return files.Root{}, err
		}
		return s.Files.BotRoot(b.Handle), nil
	}
	return files.Root{}, invalidErr("root must be \"shared\" or \"bot:<id>\"")
}

func fileErr(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return notFoundErr("file")
	}
	return err
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	es, err := root.List(r.URL.Query().Get("path"))
	if err != nil {
		return fileErr(err)
	}
	httpx.Write(w, 200, es)
	return nil
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	f, fi, err := root.Open(r.URL.Query().Get("path"))
	if err != nil {
		return fileErr(err)
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := f.Read(head)
	_, _ = f.Seek(0, io.SeekStart)
	w.Header().Set("Content-Type", files.MimeType(fi.Name(), head[:n]))
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	return nil
}

// MaxFileWrite is the largest file PUT accepted.
const MaxFileWrite = 512 << 20

func (s *Server) writeFile(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxFileWrite)
	e, err := root.Write(r.URL.Query().Get("path"), r.Body)
	if err != nil {
		return fileErr(err)
	}
	httpx.Write(w, 200, e)
	return nil
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) error {
	root, err := s.root(r)
	if err != nil {
		return err
	}
	if err := root.Delete(r.URL.Query().Get("path")); err != nil {
		return fileErr(err)
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) searchFiles(w http.ResponseWriter, r *http.Request) error {
	if r.URL.Query().Get("root") == "all" {
		return s.searchAllFiles(w, r)
	}
	root, err := s.root(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	limit, err := queryInt(r, "limit", 0, 0)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), files.SearchTime)
	defer cancel()
	res, err := root.Search(ctx, files.SearchQuery{Text: q.Get("q"), Contents: q.Get("contents") == "true", Path: q.Get("path"), Limit: limit})
	if err != nil {
		return fileErr(err)
	}
	httpx.Write(w, 200, res)
	return nil
}

// maxFound is how many files or memories a search over everything gives.
const maxFound = 50

func foundLimit(r *http.Request) (int, error) {
	n, err := queryInt(r, "limit", maxFound, 0)
	if n == 0 || n > maxFound {
		n = maxFound
	}
	return n, err
}

// searchAllFiles looks in the folders of all bots and the shared one.
func (s *Server) searchAllFiles(w http.ResponseWriter, r *http.Request) error {
	limit, err := foundLimit(r)
	if err != nil {
		return err
	}
	bots, err := s.Store.Bots(r.Context())
	if err != nil {
		return err
	}
	roots := []files.NamedRoot{{Name: "shared", Root: s.Files.SharedRoot()}}
	for _, b := range bots {
		roots = append(roots, files.NamedRoot{Name: "bot:" + b.ID, Root: s.Files.BotRoot(b.Handle)})
	}
	ctx, cancel := context.WithTimeout(r.Context(), files.SearchTime)
	defer cancel()
	hits, more := files.SearchAll(ctx, roots, r.URL.Query().Get("q"), limit)
	httpx.Write(w, 200, map[string]any{"hits": hits, "truncated": more})
	return nil
}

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
		return toNotFound(err, "bot")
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
	httpx.Write(w, 200, map[string]any{"files": out})
	return nil
}

// MaxUpload is the largest accepted upload.
const MaxUpload = 100 << 20

func (s *Server) upload(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxUpload+1<<20)
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return httpx.Err(400, "bad_upload", "The upload could not be read.", "Send the file as multipart form field \"file\" (at most 100 MB).")
	}
	defer f.Close()
	// The body limit above is what bounds the file.
	up, err := s.Files.SaveUpload(hdr.Filename, f, MaxUpload+1<<20)
	if err != nil {
		return err
	}
	// The app knows the type of a file better than a guess from its first bytes.
	if mt, _, err := mime.ParseMediaType(hdr.Header.Get("Content-Type")); err == nil && mt != "application/octet-stream" {
		up.MimeType = mt
	}
	if err := s.Store.CreateUpload(r.Context(), up); err != nil {
		_ = s.Files.DropUpload(up.ID)
		return err
	}
	httpx.Write(w, 201, up.AttachmentRef)
	return nil
}

func (s *Server) getUpload(w http.ResponseWriter, r *http.Request) error {
	up, err := s.Store.Upload(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "file")
	}
	f, err := os.Open(up.Path)
	if err != nil {
		return fileErr(err)
	}
	defer f.Close()
	w.Header().Set("Content-Type", up.MimeType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": up.Name}))
	http.ServeContent(w, r, up.Name, up.CreatedAt, f)
	return nil
}
