package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/domain"
)

// Client talks to an Acorn server only through the public HTTP API and the
// WebSocket, like the apps do.
type Client struct {
	Base   string
	Token  string
	Device string
	HC     *http.Client

	mu        sync.Mutex
	events    []Event
	notify    chan struct{}
	cancel    context.CancelFunc
	conn      *websocket.Conn
	forbidden map[string]int // strings that must never appear in a frame → hits
	onEvent   func(Event)
	streams   map[string]*stream // item id → text the clients saw streaming
}

// stream is the text of one assistant message as clients saw it arrive.
type stream struct {
	threadID string
	text     strings.Builder
}

// Event is one WebSocket event.
type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	Seq  int64           `json:"seq"`
}

// APIError is an error answer.
type APIError struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

// Do sends a JSON request. body and out may be nil.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HC.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var e struct {
			Error APIError `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		e.Error.Status = resp.StatusCode
		if e.Error.Message == "" {
			e.Error.Message = strings.TrimSpace(string(data))
		}
		return &e.Error
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Pair turns a pairing code into a device token.
func (c *Client) Pair(ctx context.Context, code string) error {
	var pair struct {
		Token  string        `json:"token"`
		Device domain.Device `json:"device"`
	}
	if err := c.Do(ctx, "POST", "/api/pair", map[string]any{"code": code, "deviceName": "Acorn eval", "platform": "cli"}, &pair); err != nil {
		return err
	}
	c.Token, c.Device = pair.Token, pair.Device.ID
	return nil
}

// Forbid registers a string that must never show up in a WebSocket frame.
func (c *Client) Forbid(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.forbidden == nil {
		c.forbidden = map[string]int{}
	}
	if _, ok := c.forbidden[s]; !ok {
		c.forbidden[s] = 0
	}
}

// ForbiddenHits says how many frames held s.
func (c *Client) ForbiddenHits(s string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.forbidden[s]
}

// Connect opens the WebSocket and collects events (text deltas are checked
// for forbidden strings but not kept).
func (c *Client) Connect(ctx context.Context) error {
	u, _ := url.Parse(c.Base)
	u.Scheme = strings.Replace(u.Scheme, "http", "ws", 1)
	u.Path = "/api/ws"
	ctx, cancel := context.WithCancel(ctx)
	conn, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}}})
	if err != nil {
		cancel()
		return err
	}
	conn.SetReadLimit(64 << 20)
	c.mu.Lock()
	c.cancel, c.conn = cancel, conn
	if c.notify == nil {
		c.notify = make(chan struct{}, 1)
	}
	c.mu.Unlock()
	go func() {
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var ev Event
			if json.Unmarshal(data, &ev) != nil {
				continue
			}
			c.mu.Lock()
			for s := range c.forbidden {
				if bytes.Contains(data, []byte(s)) {
					c.forbidden[s]++
				}
			}
			if ev.Type != "item.delta" {
				c.events = append(c.events, ev)
			}
			c.track(ev)
			fn := c.onEvent
			c.mu.Unlock()
			if fn != nil {
				fn(ev)
			}
			select {
			case c.notify <- struct{}{}:
			default:
			}
		}
	}()
	return nil
}

// SendEvent sends a message over the WebSocket, as an app does.
func (c *Client) SendEvent(ctx context.Context, typ string, data any) error {
	b, err := json.Marshal(map[string]any{"type": typ, "data": data})
	if err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("no WebSocket")
	}
	return conn.Write(ctx, websocket.MessageText, b)
}

// track keeps what clients see of assistant messages while they stream.
// Call with c.mu held.
func (c *Client) track(ev Event) {
	if c.streams == nil {
		c.streams = map[string]*stream{}
	}
	switch ev.Type {
	case "item.created":
		var it domain.Item
		if json.Unmarshal(ev.Data, &it) == nil && it.Kind == domain.KindAssistantMessage {
			st := &stream{threadID: it.ThreadID}
			st.text.WriteString(domain.Deref(it.Text))
			c.streams[it.ID] = st
		}
	case "item.delta":
		var d struct {
			ItemID    string `json:"itemId"`
			TextDelta string `json:"textDelta"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			if st := c.streams[d.ItemID]; st != nil {
				st.text.WriteString(d.TextDelta)
			}
		}
	}
}

// Streamed returns the text of every assistant message of a thread as it
// streamed to clients (before any later correction of the item).
func (c *Client) Streamed(threadID string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, st := range c.streams {
		if st.threadID == threadID {
			out = append(out, st.text.String())
		}
	}
	return out
}

// Close ends the WebSocket.
func (c *Client) Close() {
	c.mu.Lock()
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Mark returns the current event index; WaitFor scans from it.
func (c *Client) Mark() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

// Events returns the events from index from on.
func (c *Client) Events(from int) []Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	if from > len(c.events) {
		from = len(c.events)
	}
	return append([]Event(nil), c.events[from:]...)
}

// WaitFor waits for an event from index from that matches pred.
func (c *Client) WaitFor(ctx context.Context, from int, timeout time.Duration, pred func(Event) bool) (Event, bool) {
	deadline := time.Now().Add(timeout)
	i := from
	for {
		c.mu.Lock()
		for ; i < len(c.events); i++ {
			if pred(c.events[i]) {
				ev := c.events[i]
				c.mu.Unlock()
				return ev, true
			}
		}
		c.mu.Unlock()
		left := time.Until(deadline)
		if left <= 0 || ctx.Err() != nil {
			return Event{}, false
		}
		select {
		case <-c.notify:
		case <-ctx.Done():
		case <-time.After(min(left, 500*time.Millisecond)):
		}
	}
}

// Items returns every item of a thread, oldest first. It reads the newest
// page first and walks back, like the apps.
func (c *Client) Items(ctx context.Context, threadID string) ([]domain.Item, error) {
	return c.itemsBackwards(ctx, threadID)
}

func (c *Client) itemsBackwards(ctx context.Context, threadID string) ([]domain.Item, error) {
	var all []domain.Item
	before := int64(0)
	for {
		var page struct {
			Items   []domain.Item `json:"items"`
			HasMore bool          `json:"hasMore"`
		}
		path := fmt.Sprintf("/api/threads/%s/items?limit=200", threadID)
		if before > 0 {
			path += fmt.Sprintf("&before=%d", before)
		}
		if err := c.Do(ctx, "GET", path, nil, &page); err != nil {
			return nil, err
		}
		all = append(page.Items, all...)
		if len(page.Items) == 0 || !page.HasMore {
			return all, nil
		}
		before = page.Items[0].Seq
	}
}
