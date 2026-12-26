package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestContainersReachOnlyTheMeetingsRoute(t *testing.T) {
	t.Parallel()
	h := onlyMeetings(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for path, want := range map[string]int{
		"/api/internal/meetings/transcribe": 204, "/api/bots": 404, "/": 404, "/api/internal/voice/sessions/x": 404,
		"/api/internal/meetings/../../bots": 404,
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", nil)
		r.URL.Path = path
		if h.ServeHTTP(w, r); w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
	if ip := bridgeIP("lo"); ip != "127.0.0.1" && ip != "" { // "lo0" on a Mac
		t.Error(ip)
	}
	if bridgeIP("there-is-no-such-card") != "" {
		t.Error("an address out of nowhere")
	}
}

// The door opens again after a fault, and a fault that stays is told once.
func TestTheDoorForContainersOpensAgain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	var log bytes.Buffer
	opened := make(chan net.Listener)
	tries := 0
	listen := func(string, string) (net.Listener, error) {
		if tries++; tries <= 5 {
			return nil, errors.New("no such address")
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		opened <- ln
		return ln, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		keepDoor(ctx, slog.New(slog.NewTextHandler(&log, nil)), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "in") }),
			listen, time.Millisecond, func() string { return "bridge" })
	}()
	for range 2 {
		select {
		case ln := <-opened:
			res, err := http.Get("http://" + ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			if res.Body.Close(); string(body) != "in" {
				t.Fatalf("%q", body)
			}
			ln.Close()
		case <-time.After(10 * time.Second):
			t.Fatal("the door stays closed")
		}
	}
	cancel()
	go func() { // the one that opens while the test ends
		for range opened {
		}
	}()
	<-done
	close(opened)
	if n := strings.Count(log.String(), "cannot reach Acorn"); n != 1 {
		t.Errorf("told %d times:\n%s", n, &log)
	}
}
