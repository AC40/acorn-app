package api_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"acorn/internal/api"
)

// What a stranger sees of a server on the internet, and what a link can do.
func TestPublicInfoAndPairingLink(t *testing.T) {
	h := newHarness(t, nil)
	var mine, open map[string]any
	h.do("GET", "/api/info", nil, 200, &mine)
	token := h.token
	h.token = ""
	h.do("GET", "/api/info", nil, 200, &open)
	if mine["dataDir"] == "" || mine["hostname"] == "" {
		t.Errorf("a paired device does not see the host: %v", mine)
	}
	for _, k := range []string{"hostname", "dataDir", "os", "arch"} {
		if open[k] != "" {
			t.Errorf("a stranger sees %s = %v", k, open[k])
		}
	}

	code, err := api.NewPairingLink(context.Background(), h.app.Store, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if link := api.ConnectLink("https://a.example/", code); link != "https://a.example/connect#"+code || len(code) != 32 {
		t.Fatal(link)
	}
	// Somebody guesses six digits until pairing is blocked; the link still works, once.
	for range 10 {
		h.do("POST", "/api/pair", map[string]any{"code": "000000", "deviceName": "x", "platform": "cli"}, 400, nil)
	}
	h.do("POST", "/api/pair", map[string]any{"code": "000000", "deviceName": "x", "platform": "cli"}, 429, nil)
	h.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "x", "platform": "cli"}, 200, nil)
	h.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "x", "platform": "cli"}, 400, nil)
	h.token = token
	resp, err := http.Get(h.srv.URL + "/connect")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if page, _ := io.ReadAll(resp.Body); !strings.Contains(string(page), "acorn://pair?url=") {
		t.Errorf("the connect page does not open the app (%d)", resp.StatusCode)
	}
}
