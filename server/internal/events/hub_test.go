package events

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// serve runs a hub; the path of a request names the device.
func serve(t *testing.T, bus *Bus) (*Hub, string) {
	t.Helper()
	h := NewHub(bus, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeLimited(w, r, r.URL.Path[1:], &Limits{}) }))
	t.Cleanup(srv.Close)
	return h, srv.URL + "/"
}

type client struct {
	t  *testing.T
	ws *websocket.Conn
}

func dial(t *testing.T, url string) client {
	t.Helper()
	ws, _, err := websocket.Dial(context.Background(), url, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.SetReadLimit(-1)
	t.Cleanup(func() { ws.CloseNow() })
	return client{t, ws}
}

func (c client) read() (Event, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var ev Event
	_, b, err := c.ws.Read(ctx)
	if err == nil {
		err = json.Unmarshal(b, &ev)
	}
	return ev, err
}

func (c client) want(typ string) Event {
	c.t.Helper()
	ev, err := c.read()
	if err != nil || ev.Type != typ {
		c.t.Fatalf("got %q %s %v, want %q", ev.Type, ev.Data, err, typ)
	}
	return ev
}

// ended waits until the server closed the connection.
func (c client) ended() error {
	c.t.Helper()
	for {
		if _, err := c.read(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				c.t.Fatal("the connection is still open")
			}
			return err
		}
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func TestHubResumes(t *testing.T) {
	bus := NewBus(2)
	h, url := serve(t, bus)
	h.RestoreID = "backup"
	for i := range 4 {
		bus.Publish("x", i)
	}
	c := dial(t, url+"mac?since=2")
	var hello struct {
		DeviceID, BootID, RestoreID string
		EventSeq                    int64
	}
	if err := json.Unmarshal(c.want(TypeHello).Data, &hello); err != nil || hello.DeviceID != "mac" || hello.EventSeq != 4 ||
		hello.BootID != bus.BootID() || hello.RestoreID != "backup" {
		t.Errorf("hello %+v %v", hello, err)
	}
	for _, seq := range []int64{3, 4} {
		if ev := c.want("x"); ev.Seq != seq {
			t.Errorf("replay %d, want %d", ev.Seq, seq)
		}
	}
	bus.Publish("new", 1)
	if ev := c.want("new"); ev.Seq != 5 {
		t.Errorf("live event %d", ev.Seq)
	}

	// Away for too long, or since before a restart: load everything again.
	for _, since := range []string{"1", "99"} {
		c := dial(t, url+"mac?since="+since)
		c.want(TypeHello)
		c.want(TypeResync)
	}
}

func TestHubTalksToOneDevice(t *testing.T) {
	bus := NewBus(8)
	h, url := serve(t, bus)
	type said struct{ device, data string }
	heard := make(chan said, 1)
	h.Handle("computer.status", func(_ context.Context, device string, data json.RawMessage) { heard <- said{device, string(data)} })
	if err := h.SendTo("mac", "x", 1); !errors.Is(err, ErrOffline) {
		t.Errorf("nobody there: %v", err)
	}
	mac, second, phone := dial(t, url+"mac"), dial(t, url+"mac"), dial(t, url+"phone")
	for _, c := range []client{mac, second, phone} {
		c.want(TypeHello)
	}
	if err := h.SendTo("mac", "private", "for the Mac"); err != nil {
		t.Fatal(err)
	}
	if ev := mac.want("private"); ev.Seq != 0 { // not part of what is replayed
		t.Errorf("seq %d", ev.Seq)
	}
	second.want("private")
	bus.Publish("for all", 1)
	phone.want("for all") // and nothing before it

	send := func(c client, msg string) {
		t.Helper()
		if err := c.ws.Write(context.Background(), websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	// What makes no sense is passed over, and the connection stays.
	send(phone, `{`)
	send(phone, `{"type":"no such type"}`)
	send(phone, `{"type":"ping"}`)
	phone.want(TypePong)
	// A client cannot say that it is another device.
	send(phone, `{"type":"computer.status","deviceId":"mac","data":{"enabled":true}}`)
	if got := <-heard; got != (said{"phone", `{"enabled":true}`}) {
		t.Errorf("heard %+v", got)
	}
}

func TestPresence(t *testing.T) {
	h, url := serve(t, NewBus(8))
	conns := func() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.conns["mac"]) }
	a, b := dial(t, url+"mac"), dial(t, url+"mac")
	a.want(TypeHello)
	b.want(TypeHello)
	if got := h.OnlineDevices(); len(got) != 1 || got[0] != "mac" || !h.Online("mac") || h.Online("phone") {
		t.Errorf("online %v", got)
	}
	a.ws.CloseNow()
	until(t, "the first window is gone", func() bool { return conns() == 1 })
	if !h.Online("mac") {
		t.Error("a second window is open")
	}
	b.ws.CloseNow()
	until(t, "the second window is gone", func() bool { return conns() == 0 })
	if h.Online("mac") || len(h.OnlineDevices()) != 0 {
		t.Errorf("online %v", h.OnlineDevices())
	}
}

// A device that was removed hears nothing more, also when it was just about
// to connect: its token was checked, but its connection is not in the list yet.
func TestRemovedDeviceIsCutOff(t *testing.T) {
	bus := NewBus(8)
	h := NewHub(bus, nil)
	var removed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Path[1:]
		h.ServeLimited(w, r, id, &Limits{Current: func() bool { return id != "lost" || !removed.Load() }})
	}))
	defer srv.Close()
	url := srv.URL + "/"
	lost, mine := dial(t, url+"lost"), dial(t, url+"mine")
	lost.want(TypeHello)
	mine.want(TypeHello)
	removed.Store(true)
	h.Disconnect("lost")
	if err := lost.ended(); websocket.CloseStatus(err) == websocket.StatusTryAgainLater {
		t.Errorf("told to come back: %v", err)
	}
	until(t, "gone from the list", func() bool { return !h.Online("lost") })

	late := dial(t, url+"lost")
	late.ended()
	until(t, "gone from the list again", func() bool { return !h.Online("lost") })

	bus.Publish("news", 1)
	mine.want("news")

	// A device that only got other rights comes back.
	h.Disconnect("mine")
	mine.ended()
	dial(t, url+"mine").want(TypeHello)
}

// A client that does not read is closed with a reason that makes it connect
// again and go on where it was.
func TestSlowClientIsToldToReconnect(t *testing.T) {
	bus := NewBus(1 << 14)
	_, url := serve(t, bus)
	c := dial(t, url+"phone")
	c.want(TypeHello)
	big := make([]byte, 16<<10) // fills what the network holds
	for i := range big {
		big[i] = 'x'
	}
	for range 2048 + 1024 {
		bus.Publish("x", string(big))
	}
	last := int64(0)
	for {
		ev, err := c.read()
		if err != nil {
			if websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
				t.Errorf("closed with %v", err)
			}
			break
		}
		if ev.Seq != last+1 {
			t.Fatalf("%d after %d", ev.Seq, last)
		}
		last = ev.Seq
	}
	if last == bus.Seq() {
		t.Fatal("the client was not slow; the test tests nothing")
	}
}
