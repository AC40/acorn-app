package voice

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitWorker(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) < 3 {
			w.WriteHeader(503) // running, not registered yet
		}
	}))
	defer srv.Close()
	if !waitWorker(context.Background(), srv.URL, 5*time.Second) || asked.Load() != 3 {
		t.Fatalf("not ready after %d questions", asked.Load())
	}
	asked.Store(-1000)
	if waitWorker(context.Background(), srv.URL, 250*time.Millisecond) {
		t.Fatal("ready although the worker never registered")
	}
}
