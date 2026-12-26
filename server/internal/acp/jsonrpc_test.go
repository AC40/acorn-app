package acp

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

type noHandler struct{}

func (noHandler) HandleRequest(context.Context, string, json.RawMessage) (any, error) {
	return nil, nil
}
func (noHandler) HandleNotification(string, json.RawMessage) {}

// The trace has both directions from the first line on, also a line that the
// agent wrote before Acorn listened.
func TestTraceHasEveryLine(t *testing.T) {
	lines := make(chan string, 2)
	in, agent := io.Pipe()
	defer agent.Close()
	c := NewConn(io.MultiReader(strings.NewReader(`{"method":"early"}`+"\n"), in), io.Discard, noHandler{},
		func(dir string, line []byte) { lines <- dir + " " + string(line) })
	next := func() string {
		select {
		case l := <-lines:
			return l
		case <-time.After(5 * time.Second):
			t.Fatal("no line")
			return ""
		}
	}
	if got := next(); got != `<< {"method":"early"}` {
		t.Error(got)
	}
	if err := c.Notify("out", struct{}{}); err != nil {
		t.Fatal(err)
	}
	if got := next(); !strings.HasPrefix(got, ">> ") || !strings.Contains(got, `"method":"out"`) {
		t.Error(got)
	}
}
