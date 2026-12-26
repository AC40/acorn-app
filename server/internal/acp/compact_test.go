package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"acorn/internal/runtime"
)

func compactionLine(status, more string) string {
	return `{"sessionUpdate":"compaction_update","status":"` + status + `"` + more + `}`
}

func summaryChunk(text string) string {
	return `{"sessionUpdate":"compaction_summary_chunk","content":{"type":"text","text":"` + text + `"}}`
}

func TestCompact(t *testing.T) {
	for name, c := range map[string]struct {
		agent []string // what the agent sends
		want  string
		err   string
	}{
		"summary in chunks":       {[]string{compactionLine("in_progress", ""), summaryChunk("We talked "), summaryChunk("about bees."), compactionLine("completed", "")}, "We talked about bees.", ""},
		"summary at the end":      {[]string{compactionLine("started", ""), summaryChunk("draft"), compactionLine("completed", `,"summary":"Bees."`)}, "Bees.", ""},
		"only the last summary":   {[]string{compactionLine("running", ""), summaryChunk("first"), compactionLine("completed", ""), compactionLine("running", ""), summaryChunk("second"), compactionLine("completed", "")}, "second", ""},
		"no summary":              {[]string{compactionLine("completed", "")}, "", ""},
		"no report":               {[]string{"Compacted."}, "", ""},
		"failed":                  {[]string{compactionLine("in_progress", ""), compactionLine("failed", `,"error":"out of credit"`)}, "", "out of credit"},
		"cancelled without words": {[]string{compactionLine("cancelled", "")}, "", "the agent gave up"},
		"too short":               {[]string{compactionLine("failed", `,"error":"Not enough messages to compact."`)}, "", runtime.ErrNothingToCompact.Error()},
		"too short, only said":    {[]string{compactionLine("failed", ""), "Nothing to compact"}, "", runtime.ErrNothingToCompact.Error()},
		"too short, no report":    {[]string{"No messages to compact"}, "", runtime.ErrNothingToCompact.Error()},
		"an error, only said":     {[]string{"Error: the model is gone"}, "", "Error: the model is gone"},
	} {
		t.Run(name, func(t *testing.T) {
			h := &recHost{}
			r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h, "FAKE_COMPACT="+strings.Join(c.agent, "\n"))
			got, err := r.Compact(context.Background())
			said := ""
			if err != nil {
				said = err.Error()
			}
			if got != c.want || said != c.err {
				t.Errorf("%q %v", got, err)
			}
			if h.text("message") != "" {
				t.Errorf("shown as an answer: %q", h.text("message"))
			}
		})
	}
}

func TestCompactNeedsTheCommand(t *testing.T) {
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, &recHost{})
	r.OnUpdate("available_commands_update", json.RawMessage(`{"availableCommands":[{"name":"review"}]}`))
	if _, err := r.Compact(context.Background()); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatal(err)
	}
}

// A compaction that the agent starts by itself is told to the host.
func TestCompactionByTheAgentIsReported(t *testing.T) {
	h := &recHost{}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h)
	for _, u := range []string{compactionLine("in_progress", ""), summaryChunk("Bees."), compactionLine("completed", ""), compactionLine("failed", `,"error":"no"`)} {
		var k updateKind
		if err := json.Unmarshal([]byte(u), &k); err != nil {
			t.Fatal(err)
		}
		r.OnUpdate(k.Kind, json.RawMessage(u))
	}
	var got []runtime.Compaction
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.events {
		if c, ok := e.(runtime.Compaction); ok {
			got = append(got, c)
		}
	}
	want := []runtime.Compaction{{Status: "started"}, {Status: "completed", Summary: "Bees."}, {Status: "failed", Error: "no"}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestSummaryText(t *testing.T) {
	for in, want := range map[string]string{
		``:                             "",
		`null`:                         "",
		`"plain"`:                      "plain",
		`42`:                           "",
		`{"type":"text","text":"one"}`: "one",
		`[{"type":"text","text":"one "},{"type":"text","text":"two"}]`: "one two",
	} {
		if got := summaryText(json.RawMessage(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
