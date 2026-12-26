package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

	"acorn/internal/chatexport"
	"acorn/internal/httpx"
)

// maxExportPDF is the largest PDF a client may put in the place of the
// Markdown file.
const maxExportPDF = 200 << 20

// exportThread writes a thread as Markdown or, with files=true, as a zip with
// its attachments. The apps draw a PDF from the Markdown; to have the
// attachments with it, they send that PDF as the body of a POST.
func (s *Server) exportThread(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	opt := chatexport.Options{Thinking: q.Get("thinking") == "true", Files: q.Get("files") == "true"}
	for _, p := range []struct {
		name string
		at   *time.Time
	}{{"from", &opt.From}, {"to", &opt.To}} {
		if v := q.Get(p.name); v != "" {
			if *p.at, err = time.Parse(time.RFC3339, v); err != nil {
				return invalidErr(p.name + " must be a time such as 2026-12-24T00:00:00Z")
			}
		}
	}
	title, err := th.title(r.Context())
	if err != nil {
		return err
	}
	var pdf io.Reader
	if r.Method == http.MethodPost {
		// The answer starts only when the body is read.
		f, err := os.CreateTemp("", "acorn-export-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		defer f.Close()
		if _, err := io.Copy(f, http.MaxBytesReader(w, r.Body, maxExportPDF)); err != nil {
			return tooLarge(err, httpx.Err(413, "too_large", "This PDF is too large.", "Choose a shorter time, or export as Markdown."))
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		pdf, opt.Files = f, true
	}
	x, err := chatexport.New(r.Context(), s.Store, th.id(), title, opt)
	switch {
	case errors.Is(err, chatexport.ErrNothing):
		return httpx.Err(409, "nothing_to_export", "There are no messages in this time.", "Choose another time.")
	case errors.Is(err, chatexport.ErrTooLarge):
		return httpx.Err(413, "too_large", "The attachments are too much for one zip.", "Choose a shorter time, or leave the attachments out.")
	case err != nil:
		return err
	}
	name, kind := x.Name+".md", "text/markdown; charset=utf-8"
	if opt.Files {
		name, kind = x.Name+".zip", "application/zip"
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "no-store")
	if opt.Files {
		err = x.Zip(r.Context(), w, pdf)
	} else {
		err = x.Markdown(r.Context(), w)
	}
	if err != nil {
		// The answer has begun: only a broken connection says that the file
		// is not whole.
		s.Log.Warn("chat export stopped", "err", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}
