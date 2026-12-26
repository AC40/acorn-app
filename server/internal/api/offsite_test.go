package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"acorn/internal/backup"
)

func TestOffsiteOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	var o backup.Overview
	h.do("GET", "/api/backups", nil, 200, &o)
	if o.Offsite.On || o.Offsite.State != "off" || o.Offsite.HasPassword {
		t.Fatalf("it is not off at the start: %+v", o.Offsite)
	}
	// Nothing leaves the server without a password of the user.
	h.do("PATCH", "/api/backups/offsite", map[string]any{"on": true, "host": "127.0.0.1", "user": "u", "login": "the login"}, 400, nil)
	raw := h.do("PATCH", "/api/backups/offsite", map[string]any{"host": "127.0.0.1", "port": 1, "user": "u", "login": "the login", "password": "long enough"}, 200, &o)
	if !o.Offsite.HasPassword || !o.Offsite.HasLogin || strings.Contains(string(raw), "the login") || strings.Contains(string(raw), "long enough") {
		t.Fatalf("saved: %s", raw)
	}
	// Nobody listens on that port.
	for _, call := range [][2]string{{"POST", "/api/backups/offsite/test"}, {"GET", "/api/backups/offsite/files"}} {
		if b := h.do(call[0], call[1], nil, 409, nil); !strings.Contains(string(b), `"unreachable"`) {
			t.Fatalf("%v: %s", call, b)
		}
	}
	h.do("POST", "/api/backups/offsite/copy", nil, 400, nil) // it is off
	h.do("POST", "/api/backups/offsite/files/notes.txt/fetch", nil, 404, nil)

	bot := h.createBot("Ann", nil)
	tok, _ := h.app.Tokens.Token(t.Context(), bot.ID)
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/backups/offsite/files", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); resp.StatusCode != 401 {
		t.Fatalf("a bot got %d %s", resp.StatusCode, b)
	}
}
