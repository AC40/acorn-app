// Package acornclient talks to a running Acorn server only through the
// public HTTP API and the WebSocket, like the apps do. The evals and the
// end-to-end tests use it.
package acornclient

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

	"github.com/coder/websocket"

	"acorn/internal/domain"
)

// Client is one paired device.
type Client struct {
	Base   string
	Token  string
	Device string
	HC     *http.Client

	// OnEvent gets every event. Set it before Connect.
	OnEvent func(Event)

	mu     sync.Mutex
	cancel context.CancelFunc
	conn   *websocket.Conn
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
	return strings.TrimSpace(fmt.Sprintf("HTTP %d %s: %s %s", e.Status, e.Code, e.Message, e.Hint))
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
func (c *Client) Pair(ctx context.Context, code, name, platform string) error {
	var pair struct {
		Token  string        `json:"token"`
		Device domain.Device `json:"device"`
	}
	if err := c.Do(ctx, "POST", "/api/pair", map[string]any{"code": code, "deviceName": name, "platform": platform}, &pair); err != nil {
		return err
	}
	c.Token, c.Device = pair.Token, pair.Device.ID
	return nil
}

// Connect opens the WebSocket. It stays open after ctx, until Close.
func (c *Client) Connect(ctx context.Context) error {
	u, _ := url.Parse(c.Base)
	u.Scheme = strings.Replace(u.Scheme, "http", "ws", 1)
	u.Path = "/api/ws"
	open, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer context.AfterFunc(ctx, cancel)()
	conn, _, err := websocket.Dial(open, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}}})
	if err != nil {
		cancel()
		return err
	}
	conn.SetReadLimit(64 << 20)
	c.mu.Lock()
	c.cancel, c.conn = cancel, conn
	c.mu.Unlock()
	go func() {
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(open)
			if err != nil {
				return
			}
			var ev Event
			if json.Unmarshal(data, &ev) != nil {
				continue
			}
			c.OnEvent(ev)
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

// Close ends the WebSocket.
func (c *Client) Close() {
	c.mu.Lock()
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Items returns every item of a thread, oldest first. It reads the newest
// page first and walks back, like the apps.
func (c *Client) Items(ctx context.Context, threadID string) ([]domain.Item, error) {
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
