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

type Handler func(ctx context.Context, deviceID string, data json.RawMessage)

const pingEvery = 30 * time.Second

const maxScreenshotMessage = 32 << 20

type Hub struct {
	bus *Bus
	log *slog.Logger

	mu       sync.Mutex
	conns    map[string]map[*wsConn]struct{}
	handlers map[string]Handler

	LastRestoreID string
}

type Limits struct {
	Rights        domain.Rights
	ListensOnlyTo func(typ string) bool
	StillValid    func() bool
}

type wsConn struct {
	limited  bool
	deviceID string
	out      chan []byte
	cancel   context.CancelFunc
}

func NewHub(bus *Bus, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{bus: bus, log: log, conns: map[string]map[*wsConn]struct{}{}, handlers: map[string]Handler{}}
}

func (h *Hub) Handle(typ string, fn Handler) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handlers[typ] = fn
}

func (h *Hub) Online(deviceID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns[deviceID]) > 0
}

func (h *Hub) OnlineDevices() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Collect(maps.Keys(h.conns))
}

type unsequencedMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

var ErrOffline = errors.New("device is not connected")

func (h *Hub) SendTo(deviceID, typ string, data any) error {
	raw, err := json.Marshal(unsequencedMessage{typ, data})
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

func (h *Hub) ServeLimited(w http.ResponseWriter, r *http.Request, deviceID string, lim *Limits) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(maxScreenshotMessage)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	sub, missed, latest, resumed := h.bus.Subscribe(since, 2048)
	defer sub.Close()

	c := &wsConn{limited: lim.ListensOnlyTo != nil, deviceID: deviceID, out: make(chan []byte, 256), cancel: cancel}
	defer h.remove(c)
	if !h.addThenRecheckRights(c, lim) {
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
	hello := map[string]any{"deviceId": deviceID, "serverTime": time.Now().UTC(), "eventSeq": latest, "bootId": h.bus.BootID()}
	if lim.Rights != "" {
		hello["rights"] = lim.Rights
	}
	if h.LastRestoreID != "" {
		hello["restoreId"] = h.LastRestoreID
	}
	if err := write(unsequencedMessage{TypeHello, hello}); err != nil {
		return
	}
	if !resumed {
		if err := write(unsequencedMessage{TypeResync, map[string]any{"eventSeq": latest}}); err != nil {
			return
		}
	}
	for _, ev := range missed {
		if lim.ListensOnlyTo != nil && !lim.ListensOnlyTo(ev.Type) {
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
				ws.Close(websocket.StatusTryAgainLater, "fell behind, reconnect")
				return
			}
			if lim.ListensOnlyTo != nil && !lim.ListensOnlyTo(ev.Type) {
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
			raw, _ := json.Marshal(unsequencedMessage{TypePong, struct{}{}})
			select {
			case c.out <- raw:
			default:
			}
			continue
		}
		if c.limited {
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

func (h *Hub) addThenRecheckRights(c *wsConn, lim *Limits) bool {
	h.add(c)
	return lim.StillValid == nil || lim.StillValid()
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

func (h *Hub) Disconnect(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.conns[deviceID] {
		c.cancel()
	}
}
