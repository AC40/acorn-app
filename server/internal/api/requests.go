package api

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"time"
)

// slowFrom is the time from which a request stands in the log.
const slowFrom = time.Second

// logged writes slow and failed requests down: the pattern of the route, never
// the address with its ids and words. The answer has the id of the request, so
// that a line can be found again.
func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" { // a live connection has no end to wait for
			next.ServeHTTP(w, r)
			return
		}
		var b [4]byte
		_, _ = rand.Read(b[:])
		id := "r" + hex.EncodeToString(b[:])
		w.Header().Set("X-Request-Id", id)
		sw := &statusWriter{ResponseWriter: w}
		start := time.Now()
		defer func() {
			took := time.Since(start)
			args := []any{"route", route(r), "status", sw.status, "ms", took.Milliseconds(), "request", id}
			switch {
			case sw.status >= 500:
				s.Log.Warn("api: a request failed", args...)
			case took >= slowFrom && mayBeSlow(r):
				s.Log.Info("api: a slow request", args...)
			default:
				s.Log.Debug("api: request", args...)
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

// route is the pattern that took the request ("GET /api/bots/{id}").
func route(r *http.Request) string {
	if r.Pattern == "" {
		return "none"
	}
	return r.Pattern
}

// mayBeSlow: calls of agents wait for tools and for the user, so their time
// says nothing about the server.
func mayBeSlow(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/internal/")
}

// statusWriter remembers how the answer began.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(status int) {
	if w.status < 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// ReadFrom keeps the direct way from a file to the network.
func (w *statusWriter) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return io.Copy(w.ResponseWriter, r)
}

// Flush is for handlers that ask for http.Flusher.
func (w *statusWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }
