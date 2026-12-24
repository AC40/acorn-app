package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestContainersReachOnlyTheMeetingsRoute(t *testing.T) {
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
