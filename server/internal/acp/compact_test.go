package acp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
		agent []string
		want  string
		err   string
	}{
		"summary in chunks":       {[]string{compactionLine("in_progress", ""), summaryChunk("We talked "), summaryChunk("about bees."), compactionLine("completed", "")}, "We talked about bees.", ""},
		"summary at the end":      {[]string{compactionLine("started", ""), summaryChunk("draft"), compactionLine("completed", `,"summary":"Bees."`)}, "Bees.", ""},
		"only the last summary":   {[]string{compactionLine("running", ""), summaryChunk("first"), compactionLine("completed", ""), compactionLine("running", ""), summaryChunk("second"), compactionLine("completed", "")}, "second", ""},
		"the end told twice":      {[]string{compactionLine("in_progress", `,"compactionId":"c1"`), compactionLine("completed", `,"compactionId":"c1","summary":"Bees."`), compactionLine("completed", `,"compactionId":"c1"`)}, "Bees.", ""},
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

func reportedCompactions(t *testing.T, updates ...string) []runtime.Compaction {
	t.Helper()
	h := &recHost{}
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, h)
	for _, u := range updates {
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
	return got
}

func TestCompactionByTheAgentIsReported(t *testing.T) {
	got := reportedCompactions(t, compactionLine("in_progress", ""), summaryChunk("Bees."), compactionLine("completed", ""), compactionLine("failed", `,"error":"no"`))
	want := []runtime.Compaction{{Status: "started"}, {Status: "completed", Summary: "Bees."}, {Status: "failed", Error: "no"}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
}

func TestOneCompactionIsReportedOnce(t *testing.T) {
	one, two := `,"compactionId":"c1"`, `,"compactionId":"c2"`
	got := reportedCompactions(t,
		compactionLine("in_progress", one), compactionLine("completed", one+`,"summary":"Bees."`), compactionLine("completed", one),
		compactionLine("in_progress", two), compactionLine("completed", two+`,"summary":"Wasps."`), compactionLine("completed", two))
	want := []runtime.Compaction{{Status: "started"}, {Status: "completed", Summary: "Bees."}, {Status: "started"}, {Status: "completed", Summary: "Wasps."}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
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
