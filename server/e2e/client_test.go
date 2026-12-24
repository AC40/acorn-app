//go:build e2e

package e2e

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
	"testing"
	"time"

	"github.com/coder/websocket"

	"acorn/internal/domain"
)

// Client talks to a deployed Acorn server only through the public HTTP API
// and the WebSocket, like the apps do.
type Client struct {
	Base   string
	Token  string
	HC     *http.Client
	Device string

	mu     sync.Mutex
	events []Event
	notify chan struct{}
	raw    bytes.Buffer // every WebSocket frame, for leak checks
	cancel context.CancelFunc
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
	return fmt.Sprintf("HTTP %d %s: %s (%s)", e.Status, e.Code, e.Message, e.Hint)
}

// Do sends a JSON request. out may be nil.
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

// Must is Do that fails the test.
func (c *Client) Must(t *testing.T, method, path string, body, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := c.Do(ctx, method, path, body, out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

// Connect opens the WebSocket and collects events.
func (c *Client) Connect(ctx context.Context) error {
	u, _ := url.Parse(c.Base)
	u.Scheme = strings.Replace(u.Scheme, "http", "ws", 1)
	u.Path = "/api/ws"
	ctx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	conn, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}}})
	if err != nil {
		cancel()
		return err
	}
	conn.SetReadLimit(64 << 20)
	c.notify = make(chan struct{}, 1)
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
			c.raw.Write(data)
			c.raw.WriteByte('\n')
			c.events = append(c.events, ev)
			c.mu.Unlock()
			select {
			case c.notify <- struct{}{}:
			default:
			}
		}
	}()
	return nil
}

// Close ends the WebSocket.
func (c *Client) Close() {
	if c.cancel != nil {
		c.cancel()
	}
}

// Mark returns the current event index; WaitFor scans from it.
func (c *Client) Mark() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

// Events returns events from index from on.
func (c *Client) Events(from int) []Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Event(nil), c.events[from:]...)
}

// RawWS returns every WebSocket frame seen so far.
func (c *Client) RawWS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.raw.String()
}

// WaitFor waits for an event from index from that matches pred.
func (c *Client) WaitFor(from int, timeout time.Duration, pred func(Event) bool) (Event, int, bool) {
	deadline := time.Now().Add(timeout)
	i := from
	for {
		c.mu.Lock()
		for ; i < len(c.events); i++ {
			if pred(c.events[i]) {
				ev := c.events[i]
				c.mu.Unlock()
				return ev, i, true
			}
		}
		c.mu.Unlock()
		left := time.Until(deadline)
		if left <= 0 {
			return Event{}, i, false
		}
		select {
		case <-c.notify:
		case <-time.After(min(left, time.Second)):
		}
	}
}

// --- typed helpers ---

func (c *Client) CreateBot(t *testing.T, in map[string]any) domain.Bot {
	t.Helper()
	var b domain.Bot
	c.Must(t, "POST", "/api/bots", in, &b)
	return b
}

func (c *Client) Items(t *testing.T, threadID string) []domain.Item {
	t.Helper()
	var all []domain.Item
	after := int64(0)
	for {
		var page struct {
			Items   []domain.Item `json:"items"`
			HasMore bool          `json:"hasMore"`
		}
		c.Must(t, "GET", fmt.Sprintf("/api/threads/%s/items?after=%d&limit=200", threadID, after), nil, &page)
		all = append(all, page.Items...)
		if len(page.Items) == 0 || !page.HasMore {
			return all
		}
		after = page.Items[len(page.Items)-1].Seq
	}
}

// TurnResult is what a finished turn left in the thread.
type TurnResult struct {
	TurnID string
	Status string
	Items  []domain.Item
	Final  string // last assistant message text
	Deltas int    // item.delta events seen for this turn's items
}

func (r TurnResult) ToolCalls() []domain.ToolCallData {
	var out []domain.ToolCallData
	for _, it := range r.Items {
		if it.Kind == domain.KindToolCall {
			var d domain.ToolCallData
			_ = json.Unmarshal(it.Data, &d)
			out = append(out, d)
		}
	}
	return out
}

// UsedTool reports whether a tool call of the turn names tool (or has it in
// its title) and did not fail.
func (r TurnResult) UsedTool(tool string) bool {
	for _, d := range r.ToolCalls() {
		if (domain.Deref(d.Tool) == tool || strings.Contains(d.Title, tool)) && d.Status != "failed" {
			return true
		}
	}
	return false
}

func (r TurnResult) Describe() string {
	var b strings.Builder
	for _, it := range r.Items {
		txt := strings.ReplaceAll(domain.Deref(it.Text), "\n", " ")
		if len(txt) > 160 {
			txt = txt[:160] + "…"
		}
		fmt.Fprintf(&b, "  [%s %s] %s\n", it.Kind, it.Status, txt)
	}
	return b.String()
}

// Send posts a user message and waits for the turn it starts to finish.
func (c *Client) Send(t *testing.T, bot domain.Bot, text string, timeout time.Duration) TurnResult {
	t.Helper()
	mark := c.Mark()
	var it domain.Item
	c.Must(t, "POST", "/api/threads/"+bot.ThreadID+"/messages", map[string]any{"text": text}, &it)
	return c.WaitTurnOfItem(t, bot, it.ID, mark, timeout)
}

// WaitTurnOfItem waits for the turn that an input item starts.
func (c *Client) WaitTurnOfItem(t *testing.T, bot domain.Bot, itemID string, mark int, timeout time.Duration) TurnResult {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var turnID string
	_, _, ok := c.WaitFor(mark, timeout, func(ev Event) bool {
		if ev.Type != "item.updated" && ev.Type != "item.created" {
			return false
		}
		var x domain.Item
		if json.Unmarshal(ev.Data, &x) != nil || x.ID != itemID || x.TurnID == nil {
			return false
		}
		turnID = *x.TurnID
		return true
	})
	if !ok {
		t.Fatalf("the turn for item %s did not start in %s", itemID, timeout)
	}
	return c.WaitTurn(t, bot, turnID, mark, time.Until(deadline))
}

// WaitTurn waits for turn.completed of turnID and collects its items.
func (c *Client) WaitTurn(t *testing.T, bot domain.Bot, turnID string, mark int, timeout time.Duration) TurnResult {
	t.Helper()
	ev, _, ok := c.WaitFor(mark, timeout, func(ev Event) bool {
		if ev.Type != "turn.completed" {
			return false
		}
		var d struct {
			TurnID string `json:"turnId"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		return d.TurnID == turnID
	})
	if !ok {
		t.Fatalf("turn %s of %s did not finish in %s", turnID, bot.Name, timeout)
	}
	var d struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(ev.Data, &d)
	res := TurnResult{TurnID: turnID, Status: d.Status}
	ids := map[string]bool{}
	for _, it := range c.Items(t, bot.ThreadID) {
		if it.TurnID != nil && *it.TurnID == turnID {
			res.Items = append(res.Items, it)
			ids[it.ID] = true
			if it.Kind == domain.KindAssistantMessage && strings.TrimSpace(domain.Deref(it.Text)) != "" {
				res.Final = domain.Deref(it.Text)
			}
		}
	}
	for _, e := range c.Events(mark) {
		if e.Type == "item.delta" {
			var dd struct {
				ItemID string `json:"itemId"`
			}
			_ = json.Unmarshal(e.Data, &dd)
			if ids[dd.ItemID] {
				res.Deltas++
			}
		}
	}
	return res
}
