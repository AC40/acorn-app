package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// compressFrom is the size from which packing an answer is worth it: a smaller
// one fits into one packet anyway.
const compressFrom = 1 << 10

// packers are reused: each one holds about 800 KB of tables. BestSpeed: chat
// JSON gets hardly smaller with more work, and the server often is a small one.
var packers = sync.Pool{New: func() any {
	z, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
	return z
}}

// compress packs the JSON and text answers of the API for clients that take
// gzip. It leaves alone the WebSocket, parts of files (Range), what is packed
// already (pictures, sound, zips), and the calls of programs on this machine
// (/mcp, /api/internal), which would only pay for it.
//
// Packing next to a secret can leak it when somebody else can make the client
// send requests and see their size (BREACH). Nobody can here: every call needs
// a token in its header, which no web page can add.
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
		// Not reached after a panic: half an answer must not get a proper end.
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

// compressor holds back the start of an answer until it is clear whether
// packing it is worth it.
type compressor struct {
	http.ResponseWriter
	status int // 0: the handler has not said it yet
	held   []byte
	plain  bool // decided: as it is
	z      *gzip.Writer
}

// Unwrap lets http.ResponseController reach the connection (deadlines).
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

// ReadFrom keeps the direct way from a file to the network for what is not packed.
func (c *compressor) ReadFrom(r io.Reader) (int64, error) {
	if c.plain {
		return io.Copy(c.ResponseWriter, r)
	}
	return io.Copy(struct{ io.Writer }{c}, r)
}

// FlushError sends what is there now. An answer that is sent in small pieces
// from its start is not packed: nobody knows whether it gets long.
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

// leave sends the answer as it is.
func (c *compressor) leave() {
	c.plain = true
	c.ResponseWriter.WriteHeader(c.status)
	if len(c.held) > 0 {
		_, _ = c.ResponseWriter.Write(c.held)
		c.held = nil
	}
}

// pack decides with p, the write that made the answer long enough.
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
	h.Del("Accept-Ranges") // the places in the packed answer are others than in the file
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

// packable says whether a kind of answer gets smaller. Events are not packed:
// each has to arrive at once.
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
