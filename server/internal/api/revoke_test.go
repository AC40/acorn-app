package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/api"
	"acorn/internal/domain"
)

// The user lost a phone and removes it on the Mac. The phone is connected at
// that moment: it is cut off, and hears and reads nothing any more.
func TestRemovedDeviceLosesItsOpenWebSocket(t *testing.T) {
	h := newHarness(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mac := h.token
	code, _, err := api.NewPairingCode(ctx, h.app.Store, domain.RightsAll)
	if err != nil {
		t.Fatal(err)
	}
	var phone struct {
		Token  string
		Device domain.Device
	}
	h.do("POST", "/api/pair", map[string]any{"code": code, "deviceName": "Phone", "platform": "ios"}, 200, &phone)
	open := func(token string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(h.srv.URL, "http")+"/api/ws?token="+token, nil)
	}
	lost, _, err := open(phone.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer lost.CloseNow()
	mine, _, err := open(mac)
	if err != nil {
		t.Fatal(err)
	}
	defer mine.CloseNow()
	for _, c := range []*websocket.Conn{lost, mine} {
		if _, _, err := c.Read(ctx); err != nil { // hello
			t.Fatal(err)
		}
	}

	h.do("DELETE", "/api/devices/"+phone.Device.ID, nil, 204, nil)
	h.createBot("Secret plan", nil)
	for {
		_, b, err := lost.Read(ctx)
		if err != nil {
			break
		}
		if strings.Contains(string(b), "Secret plan") {
			t.Fatalf("the removed phone heard %s", b)
		}
	}
	if ctx.Err() != nil {
		t.Fatal("the WebSocket of the removed phone is still open")
	}
	for {
		_, b, err := mine.Read(ctx)
		if err != nil {
			t.Fatalf("the Mac was cut off, too: %v", err)
		}
		if strings.Contains(string(b), "Secret plan") {
			break
		}
	}
	if c, res, err := open(phone.Token); err == nil || res == nil || res.StatusCode != 401 {
		if c != nil {
			c.CloseNow()
		}
		t.Errorf("the phone comes back: %v %v", res, err)
	}
	h.token = phone.Token
	h.do("GET", "/api/bots", nil, 401, nil)
	h.token = mac
}
