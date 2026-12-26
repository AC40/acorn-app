package api

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/httpx"
)

func TestSlowAndFailedRequestsAreLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		log := slog.New(slog.NewTextHandler(&out, nil))
		old := slog.Default()
		slog.SetDefault(log)
		defer slog.SetDefault(old)
		s := &Server{Options: Options{Log: log}, mux: http.NewServeMux()}
		s.public("GET /api/bots/{id}/x", func(w http.ResponseWriter, r *http.Request) error {
			switch r.PathValue("id") {
			case "slow":
				time.Sleep(1200 * time.Millisecond)
			case "broken":
				return errors.New("no table")
			case "panic":
				panic("oh")
			case "missing":
				return httpx.Err(404, "not_found", "No.", "")
			}
			httpx.Write(w, 200, "ok")
			return nil
		})
		s.public("GET /api/internal/wait", func(w http.ResponseWriter, r *http.Request) error {
			time.Sleep(time.Minute) // for the user
			httpx.Write(w, 200, "ok")
			return nil
		})
		get := func(path string) (id, lines string) {
			out.Reset()
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			return w.Header().Get("X-Request-Id"), out.String()
		}
		for _, p := range []string{"/api/bots/fine/x?q=word", "/api/bots/missing/x", "/api/internal/wait", "/nothing"} {
			if id, lines := get(p); id == "" || lines != "" {
				t.Errorf("%s: id %q, log %q", p, id, lines)
			}
		}
		id, lines := get("/api/bots/slow/x?q=word")
		if !strings.Contains(lines, `msg="api: a slow request" route="GET /api/bots/{id}/x" status=200 ms=1200 request=`+id) || strings.Contains(lines, "word") {
			t.Errorf("slow: %s", lines)
		}
		for _, p := range []string{"broken", "panic"} {
			id, lines := get("/api/bots/" + p + "/x")
			if strings.Count(lines, "request="+id) != 2 || !strings.Contains(lines, "status=500") || strings.Contains(lines, "bots/"+p) {
				t.Errorf("%s: %s", p, lines)
			}
			if at := strings.Contains(lines, "requests_test.go:"); at != (p == "panic") {
				t.Errorf("%s: the log names the line of code: %v", p, at)
			}
		}
	})
}
