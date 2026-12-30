package api_test

import (
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"acorn/internal/backup"
)

func TestOffsiteOverHTTP(t *testing.T) {
	h := newHarness(t, nil)
	var o backup.Overview
	h.do("GET", "/api/backups", nil, 200, &o)
	if o.Offsite.On || o.Offsite.State != "off" || o.Offsite.HasPassword {
		t.Fatalf("it is not off at the start: %+v", o.Offsite)
	}
	h.do("PATCH", "/api/backups/offsite", map[string]any{"on": true, "host": "127.0.0.1", "user": "u", "login": "the login"}, 400, nil)
	raw := h.do("PATCH", "/api/backups/offsite", map[string]any{"host": "127.0.0.1", "port": 1, "user": "u", "login": "the login", "password": "long enough"}, 200, &o)
	if !o.Offsite.HasPassword || !o.Offsite.HasLogin || strings.Contains(string(raw), "the login") || strings.Contains(string(raw), "long enough") {
		t.Fatalf("saved: %s", raw)
	}
	for _, call := range [][2]string{{"POST", "/api/backups/offsite/test"}, {"GET", "/api/backups/offsite/files"}} {
		if b := h.do(call[0], call[1], nil, 409, nil); !strings.Contains(string(b), `"unreachable"`) {
			t.Fatalf("%v: %s", call, b)
		}
	}
	if b := h.do("POST", "/api/backups/offsite/test", map[string]any{"user": "other", "login": "another login"}, 409, nil); !strings.Contains(string(b), `"unreachable"`) {
		t.Fatalf("the test of a new place: %s", b)
	}
	if h.do("GET", "/api/backups", nil, 200, &o); o.Offsite.User != "u" || !o.Offsite.HasLogin {
		t.Fatalf("the test that failed changed the place: %+v", o.Offsite)
	}
	h.do("POST", "/api/backups/offsite/copy", nil, 400, nil)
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

func TestOffsiteTestRefusesUnreadableChangesWithoutTryingTheStoredPlace(t *testing.T) {
	h := newHarness(t, nil)
	place, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer place.Close()
	tried := make(chan struct{}, 1)
	go func() {
		for {
			c, err := place.Accept()
			if err != nil {
				return
			}
			c.Close()
			select {
			case tried <- struct{}{}:
			default:
			}
		}
	}()
	h.do("PATCH", "/api/backups/offsite", map[string]any{"host": "127.0.0.1", "port": place.Addr().(*net.TCPAddr).Port, "user": "u", "login": "the login", "password": "long enough"}, 200, nil)
	var before, after backup.Overview
	h.do("GET", "/api/backups", nil, 200, &before)
	if b := h.do("POST", "/api/backups/offsite/test", map[string]any{"port": "?"}, 400, nil); !strings.Contains(string(b), `"bad_request"`) {
		t.Fatalf("unreadable changes: %s", b)
	}
	select {
	case <-tried:
		t.Fatal("it connected to the stored place")
	default:
	}
	h.do("GET", "/api/backups", nil, 200, &after)
	if !reflect.DeepEqual(before.Offsite, after.Offsite) || !after.Offsite.HasLogin || !after.Offsite.HasPassword {
		t.Fatalf("the place changed: %+v, before %+v", after.Offsite, before.Offsite)
	}
	h.do("POST", "/api/backups/offsite/test", nil, 409, nil)
	select {
	case <-tried:
	case <-time.After(5 * time.Second):
		t.Fatal("a readable test does not reach the stored place")
	}
}
