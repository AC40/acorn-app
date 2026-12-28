package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const compressFrom = 1 << 10

var packers = sync.Pool{New: func() any {
	z, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
	return z
}}

func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/api/internal/") || r.Method == http.MethodHead ||
			r.Header.Get("Upgrade") != "" || r.Header.Get("Range") != "" || !takesGzip(r.Header.Values("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		c := &compressor{ResponseWriter: w}
		next.ServeHTTP(c, r)
		c.close()
	})
}

func takesGzip(accept []string) bool {
	any := false
	for _, part := range strings.Split(strings.Join(accept, ","), ",") {
		name, params, _ := strings.Cut(part, ";")
		on := true
		if q, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q="); ok {
			v, err := strconv.ParseFloat(q, 64)
			on = err == nil && v > 0
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "gzip":
			return on
		case "*":
			any = on
		}
	}
	return any
}

type compressor struct {
	http.ResponseWriter
	status int
	held   []byte
	plain  bool
	z      *gzip.Writer
}

func (c *compressor) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (c *compressor) decided() bool { return c.plain || c.z != nil }

func (c *compressor) WriteHeader(status int) {
	if status < 200 {
		c.ResponseWriter.WriteHeader(status)
		return
	}
	if c.status != 0 {
		return
	}
	c.status = status
	h := c.Header()
	size, err := strconv.ParseInt(h.Get("Content-Length"), 10, 64)
	kind := h.Get("Content-Type")
	if status == http.StatusNoContent || status == http.StatusNotModified || status == http.StatusPartialContent ||
		h.Get("Content-Encoding") != "" || err == nil && size < compressFrom || kind != "" && !packable(kind) {
		c.leave()
	}
}

func (c *compressor) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.WriteHeader(http.StatusOK)
	}
	switch {
	case c.plain:
		return c.ResponseWriter.Write(p)
	case c.z != nil:
		return c.z.Write(p)
	}
	if len(c.held)+len(p) < compressFrom {
		c.held = append(c.held, p...)
		return len(p), nil
	}
	return len(p), c.pack(p)
}

func (c *compressor) ReadFrom(r io.Reader) (int64, error) {
	if c.plain {
		return io.Copy(c.ResponseWriter, r)
	}
	return io.Copy(struct{ io.Writer }{c}, r)
}

func (c *compressor) FlushError() error {
	if c.status == 0 {
		c.WriteHeader(http.StatusOK)
	}
	if !c.decided() {
		c.leave()
	}
	if c.z != nil {
		if err := c.z.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(c.ResponseWriter).Flush()
}

func (c *compressor) Flush() { _ = c.FlushError() }

func (c *compressor) leave() {
	c.plain = true
	c.ResponseWriter.WriteHeader(c.status)
	if len(c.held) > 0 {
		_, _ = c.ResponseWriter.Write(c.held)
		c.held = nil
	}
}

func (c *compressor) pack(p []byte) error {
	h := c.Header()
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", http.DetectContentType(append(c.held, p[:min(len(p), 512)]...)))
	}
	if !packable(h.Get("Content-Type")) {
		c.leave()
		_, err := c.ResponseWriter.Write(p)
		return err
	}
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	h.Del("Content-Length")
	h.Del("Accept-Ranges")
	if tag := h.Get("ETag"); tag != "" && !strings.HasPrefix(tag, "W/") {
		h.Set("ETag", "W/"+tag)
	}
	c.ResponseWriter.WriteHeader(c.status)
	c.z = packers.Get().(*gzip.Writer)
	c.z.Reset(c.ResponseWriter)
	if _, err := c.z.Write(c.held); err != nil {
		return err
	}
	c.held = nil
	_, err := c.z.Write(p)
	return err
}

func (c *compressor) close() {
	if c.z != nil {
		_ = c.z.Close()
		c.z.Reset(nil)
		packers.Put(c.z)
		return
	}
	if c.status != 0 && !c.plain {
		c.leave()
	}
}

func packable(kind string) bool {
	kind, _, _ = strings.Cut(strings.ToLower(kind), ";")
	kind = strings.TrimSpace(kind)
	switch kind {
	case "text/event-stream", "application/x-ndjson":
		return false
	case "application/json", "application/javascript", "application/xml", "image/svg+xml":
		return true
	}
	return strings.HasPrefix(kind, "text/") || strings.HasSuffix(kind, "+json")
}
