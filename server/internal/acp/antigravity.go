package acp

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"acorn/internal/runtime"
)

var (
	antigravityFailure = regexp.MustCompile(`(?s)^\n⚠ (.+)\n$`)
	antigravityReset   = regexp.MustCompile(`(?i)\bresets in ((?:\d+(?:\.\d+)?[hms])+)`)
	antigravityOut     = regexp.MustCompile(`(?i)unauthenticated|authentication required`)
	antigravityNoModel = regexp.MustCompile(`(?i)error 404\b.*status: not_found`)
	antigravityDown    = regexp.MustCompile(`(?i)resource_exhausted|status: (unavailable|internal)|error (429|50[0234])\b`)
)

type agentFailure struct {
	message  string
	cause    string
	resetsAt time.Time
}

var _ runtime.CauseError = (*agentFailure)(nil)

func (e *agentFailure) Error() string { return e.message }

func (e *agentFailure) Cause() (string, time.Time) { return e.cause, e.resetsAt }

func antigravityError(chunk string, now time.Time) error {
	msg := strings.TrimSpace(antigravityFailure.FindStringSubmatch(chunk)[1])
	f := &agentFailure{message: msg}
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "quota"):
		f.cause = runtime.CauseLimit
		if m := antigravityReset.FindStringSubmatch(msg); m != nil {
			if d, err := time.ParseDuration(strings.ToLower(m[1])); err == nil {
				f.resetsAt = now.Add(d).UTC()
			}
		}
	case antigravityOut.MatchString(msg):
		f.cause = runtime.CauseSignedOut
	case antigravityNoModel.MatchString(msg):
		f.cause = runtime.CauseModel
	case antigravityDown.MatchString(msg):
		f.cause = runtime.CauseDown
	}
	return f
}

func reportsStepUsage(raw json.RawMessage) bool {
	var u struct {
		Meta struct {
			Antigravity struct {
				TurnUsage json.RawMessage `json:"turnUsage"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	return json.Unmarshal(raw, &u) == nil && u.Meta.Antigravity.TurnUsage != nil
}

func (r *Runtime) holdsFailure(t *turnState, text string) bool {
	if t == nil || !strings.HasPrefix(r.opts.AgentID, "antigravity") || !antigravityFailure.MatchString(text) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.held = text
	return true
}

func (r *Runtime) takeHeld(t *turnState) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	held := t.held
	t.held = ""
	return held
}

func (r *Runtime) releaseHeld(t *turnState, kind string, raw json.RawMessage, emit bool) {
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update":
	case "usage_update":
		if !reportsStepUsage(raw) {
			return
		}
	default:
		return
	}
	held := r.takeHeld(t)
	if held == "" {
		return
	}
	r.mu.Lock()
	t.text.WriteString(held)
	r.mu.Unlock()
	if emit {
		r.emit(runtime.TextDelta{Channel: "message", Text: held})
	}
}
