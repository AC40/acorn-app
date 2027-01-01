package acp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"acorn/internal/runtime"
)

const compactCommand = "compact"

var _ runtime.Compactor = (*Runtime)(nil)

func (r *Runtime) Compact(ctx context.Context) (string, error) {
	if !slices.ContainsFunc(r.Commands(), func(c runtime.Command) bool { return c.Name == compactCommand }) {
		return "", runtime.ErrUnsupported
	}
	r.mu.Lock()
	r.compaction = CompactionUpdate{}
	r.compactSummary.Reset()
	r.mu.Unlock()
	res, err := r.prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: "/" + compactCommand}}}, true)
	if err != nil {
		return "", err
	}
	if res.StopReason == runtime.StopCancelled {
		return "", context.Canceled
	}
	r.mu.Lock()
	c, chunks := r.compaction, strings.TrimSpace(r.compactSummary.String())
	r.mu.Unlock()
	if s := strings.TrimSpace(summaryText(c.Summary)); s != "" {
		chunks = s
	}
	said := strings.TrimSpace(res.FinalText)
	switch c.Status {
	case "failed", "cancelled":
		if c.Error == "" {
			c.Error = "the agent gave up"
		}
		if tooShort(c.Error) || tooShort(said) {
			return "", runtime.ErrNothingToCompact
		}
		return "", errors.New(c.Error)
	case "":
		if tooShort(said) {
			return "", runtime.ErrNothingToCompact
		}
		if strings.HasPrefix(strings.ToLower(said), "error") {
			return "", errors.New(said)
		}
	}
	return chunks, nil
}

func (c CompactionUpdate) ended() bool {
	return c.Status == "completed" || c.Status == "failed" || c.Status == "cancelled"
}

func tooShort(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "not enough messages") || strings.Contains(s, "nothing to compact") || strings.Contains(s, "no messages to compact")
}

func summaryText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []ContentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		var one ContentBlock
		if json.Unmarshal(raw, &one) != nil {
			return ""
		}
		blocks = []ContentBlock{one}
	}
	var b strings.Builder
	for _, x := range blocks {
		b.WriteString(x.Text)
	}
	return b.String()
}

func (r *Runtime) onCompaction(kind string, raw json.RawMessage, emit bool) {
	if kind == "compaction_summary_chunk" {
		var c ContentChunk
		if json.Unmarshal(raw, &c) == nil {
			r.mu.Lock()
			r.compactSummary.WriteString(c.Content.Text)
			r.mu.Unlock()
		}
		return
	}
	var c CompactionUpdate
	if json.Unmarshal(raw, &c) != nil {
		return
	}
	if c.Status == "started" || c.Status == "running" {
		c.Status = "in_progress"
	}
	r.mu.Lock()
	if r.compaction.ended() && c.ID != "" && c.ID == r.compaction.ID {
		r.mu.Unlock()
		return
	}
	if c.Status == "in_progress" && r.compaction.Status != "in_progress" {
		r.compactSummary.Reset()
	}
	r.compaction = c
	chunks := r.compactSummary.String()
	r.mu.Unlock()
	if !emit {
		return
	}
	switch c.Status {
	case "in_progress":
		r.emit(runtime.Compaction{Status: "started"})
	case "completed":
		if s := summaryText(c.Summary); s != "" {
			chunks = s
		}
		r.emit(runtime.Compaction{Status: "completed", Summary: strings.TrimSpace(chunks)})
	case "failed", "cancelled":
		r.emit(runtime.Compaction{Status: "failed", Error: c.Error})
	}
}
