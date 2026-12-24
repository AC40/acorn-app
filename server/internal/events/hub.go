package events

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Handler handles one client message type.
type Handler func(ctx context.Context, deviceID string, data json.RawMessage)

// Hub serves /api/ws: it streams bus events to every connected device and
// sends targeted messages to one device.
type Hub struct {
	bus *Bus
	log *slog.Logger

	mu       sync.Mutex
	conns    map[string]map[*wsConn]struct{} // deviceID -> conns
	handlers map[string]Handler
	onChange func(deviceID string, online bool)

	PingInterval time.Duration
	// RestoreID names the last backup that was put back; it is in hello.
	// When it changes, clients drop what they hold: the data went back.
	RestoreID string
}

type wsConn struct {
	deviceID string
	out      chan []byte
	cancel   context.CancelFunc
}

// NewHub returns a hub over bus.
func NewHub(bus *Bus, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{bus: bus, log: log, conns: map[string]map[*wsConn]struct{}{}, handlers: map[string]Handler{},
		PingInterval: 30 * time.Second}
}

// Handle registers the handler for a client message type.
func (h *Hub) Handle(typ string, fn Handler) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handlers[typ] = fn
}

// OnPresence registers a callback for devices going online or offline.
func (h *Hub) OnPresence(fn func(deviceID string, online bool)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onChange = fn
}

// Online reports whether a device has at least one open WebSocket.
func (h *Hub) Online(deviceID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns[deviceID]) > 0
}

// OnlineDevices lists connected device ids.
func (h *Hub) OnlineDevices() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.conns))
	for id, cs := range h.conns {
		if len(cs) > 0 {
			out = append(out, id)
		}
	}
	return out
}

// ErrOffline is returned by SendTo when the device is not connected.
var ErrOffline = errors.New("device is not connected")

// SendTo sends a message to every connection of one device. Targeted
// messages carry no seq and are not replayed.
func (h *Hub) SendTo(deviceID, typ string, data any) error {
	raw, err := json.Marshal(Event{Type: typ, Data: mustRaw(data)})
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	cs := h.conns[deviceID]
	if len(cs) == 0 {
		return ErrOffline
	}
	sent := false
	for c := range cs {
		select {
		case c.out <- raw:
			sent = true
		default:
		}
	}
	if !sent {
		return ErrOffline
	}
	return nil
}

func mustRaw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}

// Serve upgrades the request and runs the connection until it ends. The
// caller has authenticated the device. Query parameter since=<seq> resumes.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, deviceID string) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ws.SetReadLimit(32 << 20) // screenshots come back over the socket
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	sub, replay, current, ok := h.bus.Subscribe(since, 2048)
	defer sub.Close()

	c := &wsConn{deviceID: deviceID, out: make(chan []byte, 256), cancel: cancel}
	h.add(c)
	defer h.remove(c)

	write := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		wctx, wcancel := context.WithTimeout(ctx, 15*time.Second)
		defer wcancel()
		return ws.Write(wctx, websocket.MessageText, b)
	}
	hello := map[string]any{"deviceId": deviceID, "serverTime": time.Now().UTC(), "eventSeq": current, "bootId": h.bus.BootID()}
	if h.RestoreID != "" {
		hello["restoreId"] = h.RestoreID
	}
	if err := write(Event{Type: TypeHello, Data: mustRaw(hello)}); err != nil {
		return
	}
	if !ok {
		if err := write(Event{Type: TypeResync, Data: mustRaw(map[string]any{"eventSeq": current})}); err != nil {
			return
		}
	}
	for _, ev := range replay {
		if err := write(ev); err != nil {
			return
		}
	}

	go h.readLoop(ctx, ws, c)

	ping := time.NewTicker(h.PingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			ws.Close(websocket.StatusNormalClosure, "")
			return
		case ev, open := <-sub.C:
			if !open {
				// Too slow: close so the client reconnects and resumes.
				ws.Close(websocket.StatusTryAgainLater, "fell behind, reconnect")
				return
			}
			if err := write(ev); err != nil {
				return
			}
		case raw := <-c.out:
			wctx, wcancel := context.WithTimeout(ctx, 15*time.Second)
			err := ws.Write(wctx, websocket.MessageText, raw)
			wcancel()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, pcancel := context.WithTimeout(ctx, 15*time.Second)
			err := ws.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		}
	}
}

type clientMsg struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func (h *Hub) readLoop(ctx context.Context, ws *websocket.Conn, c *wsConn) {
	defer c.cancel()
	for {
		_, b, err := ws.Read(ctx)
		if err != nil {
			return
		}
		var m clientMsg
		if err := json.Unmarshal(b, &m); err != nil {
			continue
		}
		if m.Type == "ping" {
			raw, _ := json.Marshal(Event{Type: TypePong, Data: []byte("{}")})
			select {
			case c.out <- raw:
			default:
			}
			continue
		}
		h.mu.Lock()
		fn := h.handlers[m.Type]
		h.mu.Unlock()
		if fn == nil {
			h.log.Debug("ws: unknown client message", "type", m.Type)
			continue
		}
		fn(ctx, c.deviceID, m.Data)
	}
}

func (h *Hub) add(c *wsConn) {
	h.mu.Lock()
	cs := h.conns[c.deviceID]
	if cs == nil {
		cs = map[*wsConn]struct{}{}
		h.conns[c.deviceID] = cs
	}
	first := len(cs) == 0
	cs[c] = struct{}{}
	fn := h.onChange
	h.mu.Unlock()
	if first && fn != nil {
		fn(c.deviceID, true)
	}
}

func (h *Hub) remove(c *wsConn) {
	h.mu.Lock()
	cs := h.conns[c.deviceID]
	delete(cs, c)
	last := len(cs) == 0
	if last {
		delete(h.conns, c.deviceID)
	}
	fn := h.onChange
	h.mu.Unlock()
	if last && fn != nil {
		fn(c.deviceID, false)
	}
}

// Disconnect closes every connection of a device (used on revoke).
func (h *Hub) Disconnect(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.conns[deviceID] {
		c.cancel()
	}
}
