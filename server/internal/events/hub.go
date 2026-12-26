package events

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/domain"
)

// Handler handles one client message type.
type Handler func(ctx context.Context, deviceID string, data json.RawMessage)

// pingEvery is how often a connection is asked whether it still lives.
const pingEvery = 30 * time.Second

// Hub serves /api/ws: it streams bus events to every connected device and
// sends targeted messages to one device.
type Hub struct {
	bus *Bus
	log *slog.Logger

	mu       sync.Mutex
	conns    map[string]map[*wsConn]struct{} // deviceID -> conns
	handlers map[string]Handler

	// RestoreID names the last backup that was put back; it is in hello.
	// When it changes, clients drop what they hold: the data went back.
	RestoreID string
}

// Limits is what one connection may see and send.
type Limits struct {
	// Rights is what the device may do. It is in hello.
	Rights domain.Rights
	// Sees reports whether the device gets events of a type; nil = all. A
	// device that does not get all of them also gets no targeted messages,
	// and what it sends is dropped.
	Sees func(typ string) bool
	// Current reports whether the device still has these rights. It is asked
	// once the connection can be found by Disconnect, so that a change in
	// between is not missed.
	Current func() bool
}

type wsConn struct {
	limited  bool
	deviceID string
	out      chan []byte
	cancel   context.CancelFunc
}

// NewHub returns a hub over bus.
func NewHub(bus *Bus, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{bus: bus, log: log, conns: map[string]map[*wsConn]struct{}{}, handlers: map[string]Handler{}}
}

// Handle registers the handler for a client message type.
func (h *Hub) Handle(typ string, fn Handler) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handlers[typ] = fn
}

// Online reports whether a device has at least one open WebSocket.
func (h *Hub) Online(deviceID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns[deviceID]) > 0
}

// OnlineDevices lists the devices that have a WebSocket open.
func (h *Hub) OnlineDevices() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Collect(maps.Keys(h.conns))
}

// message is an event for one device: it has no seq.
type message struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// ErrOffline is returned by SendTo when the device is not connected.
var ErrOffline = errors.New("device is not connected")

// SendTo sends a message to every connection of one device. Targeted
// messages carry no seq and are not replayed.
func (h *Hub) SendTo(deviceID, typ string, data any) error {
	raw, err := json.Marshal(message{typ, data})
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
		if c.limited {
			continue
		}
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

// ServeLimited upgrades the request and runs the connection within lim until it
// ends. The caller has authenticated the device. Query parameter since=<seq>
// resumes.
func (h *Hub) ServeLimited(w http.ResponseWriter, r *http.Request, deviceID string, lim *Limits) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer ws.CloseNow()       // no effect after a proper close
	ws.SetReadLimit(32 << 20) // screenshots come back over the socket
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	sub, replay, current, ok := h.bus.Subscribe(since, 2048)
	defer sub.Close()

	c := &wsConn{limited: lim.Sees != nil, deviceID: deviceID, out: make(chan []byte, 256), cancel: cancel}
	h.add(c)
	defer h.remove(c)
	if lim.Current != nil && !lim.Current() {
		ws.Close(websocket.StatusPolicyViolation, "the rights of this device have changed")
		return
	}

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
	if lim.Rights != "" {
		hello["rights"] = lim.Rights
	}
	if h.RestoreID != "" {
		hello["restoreId"] = h.RestoreID
	}
	if err := write(message{TypeHello, hello}); err != nil {
		return
	}
	if !ok {
		if err := write(message{TypeResync, map[string]any{"eventSeq": current}}); err != nil {
			return
		}
	}
	for _, ev := range replay {
		if lim.Sees != nil && !lim.Sees(ev.Type) {
			continue
		}
		if err := write(ev); err != nil {
			return
		}
	}

	go h.readLoop(ctx, ws, c)

	ping := time.NewTicker(pingEvery)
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
			if lim.Sees != nil && !lim.Sees(ev.Type) {
				continue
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
			raw, _ := json.Marshal(message{TypePong, struct{}{}})
			select {
			case c.out <- raw:
			default:
			}
			continue
		}
		if c.limited {
			continue // it may not act for the user's computer or answer with their data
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
	defer h.mu.Unlock()
	cs := h.conns[c.deviceID]
	if cs == nil {
		cs = map[*wsConn]struct{}{}
		h.conns[c.deviceID] = cs
	}
	cs[c] = struct{}{}
}

func (h *Hub) remove(c *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cs := h.conns[c.deviceID]
	if delete(cs, c); len(cs) == 0 {
		delete(h.conns, c.deviceID)
	}
}

// Disconnect closes every connection of a device that was removed or got other
// rights. One that is just being opened finds out by itself (Limits.Current).
func (h *Hub) Disconnect(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.conns[deviceID] {
		c.cancel()
	}
}
