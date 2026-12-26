//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/eval/acornclient"
	"acorn/internal/domain"
)

// client is the paired device of the tests: a failed call ends the test.
type client struct {
	*acornclient.Client
	*acornclient.Recorder
	streamed sync.Map // the ids of the items whose text arrived in pieces
}

func (c *client) onEvent(ev acornclient.Event) {
	if ev.Type == "item.delta" {
		var d struct{ ItemID string }
		_ = json.Unmarshal(ev.Data, &d)
		c.streamed.Store(d.ItemID, true)
	}
	c.Add(ev)
}

// Must is Do that fails the test.
func (c *client) Must(t *testing.T, method, path string, body, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := c.Do(ctx, method, path, body, out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

func (c *client) Items(t *testing.T, threadID string) []domain.Item {
	t.Helper()
	items, err := c.Client.Items(t.Context(), threadID)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// Post sends a user message without waiting.
func (c *client) Post(t *testing.T, bot domain.Bot, text string) domain.Item {
	t.Helper()
	var it domain.Item
	c.Must(t, "POST", "/api/threads/"+bot.ThreadID+"/messages", map[string]any{"text": text}, &it)
	return it
}

// Send posts a user message and waits for the turn it starts to finish.
func (c *client) Send(t *testing.T, bot domain.Bot, text string) acornclient.Turn {
	t.Helper()
	mark := c.Mark()
	return c.WaitTurnOfItem(t, bot, c.Post(t, bot, text).ID, mark)
}

// WaitTurnOfItem waits for the turn that an input item starts, and for its end.
func (c *client) WaitTurnOfItem(t *testing.T, bot domain.Bot, itemID string, mark int) acornclient.Turn {
	t.Helper()
	deadline := time.Now().Add(turnWait)
	turnID, ok := c.WaitTurnStart(t.Context(), itemID, mark, turnWait)
	if !ok {
		t.Fatalf("the turn for item %s did not start in %s", itemID, turnWait)
	}
	return c.WaitTurn(t, bot, turnID, mark, time.Until(deadline))
}

// WaitTurn waits for the end of a turn and collects its items.
func (c *client) WaitTurn(t *testing.T, bot domain.Bot, turnID string, mark int, timeout time.Duration) acornclient.Turn {
	t.Helper()
	status, ok := c.WaitTurnEnd(t.Context(), turnID, mark, timeout)
	if !ok {
		t.Fatalf("turn %s of %s did not finish in %s", turnID, bot.Name, timeout)
	}
	return acornclient.NewTurn(c.Items(t, bot.ThreadID), turnID, status)
}

func describe(turn acornclient.Turn) string {
	var b strings.Builder
	for _, it := range turn.Items {
		fmt.Fprintf(&b, "  [%s %s] %s\n", it.Kind, it.Status, excerpt(domain.Deref(it.Text)))
	}
	return b.String()
}
