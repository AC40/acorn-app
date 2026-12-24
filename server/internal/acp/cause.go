package acp

import (
	"encoding/json"
	"strings"
	"time"

	"acorn/internal/runtime"
)

// CodeQuota is what claude-agent-acp and codex-acp answer when the plan or
// the credit is used up. Data then often says when it starts again.
const CodeQuota = -32003

// quotaData is the data of a failed prompt, as far as the agents send it.
type quotaData struct {
	ResetsAt  string `json:"resetsAt"` // RFC 3339
	ErrorKind string `json:"errorKind"`
	RateLimit struct {
		ResetsAt json.Number `json:"resetsAt"` // Unix seconds
		Status   string      `json:"status"`
	} `json:"rateLimit"`
	Details string `json:"details"`
	Message string `json:"message"`
}

func (e *RPCError) quota() quotaData {
	var d quotaData
	_ = json.Unmarshal(e.Data, &d)
	return d
}

var _ runtime.CauseError = (*RPCError)(nil)

// Cause implements runtime.CauseError ("" when the error does not say).
func (e *RPCError) Cause() (string, time.Time) {
	d := e.quota()
	var at time.Time
	if t, err := time.Parse(time.RFC3339, d.ResetsAt); err == nil {
		at = t.UTC()
	} else if n, err := d.RateLimit.ResetsAt.Float64(); err == nil && n > 0 {
		at = time.Unix(int64(n), 0).UTC()
	}
	if e.Code == CodeQuota {
		return runtime.CauseLimit, at
	}
	if d.ErrorKind == "rate_limit" {
		if d.RateLimit.Status == "rejected" {
			return runtime.CauseLimit, at
		}
		return runtime.CauseDown, time.Time{} // too many requests at once: passes soon
	}
	switch d.ErrorKind {
	case "overloaded", "server_error":
		return runtime.CauseDown, time.Time{}
	case "billing_error":
		return runtime.CauseLimit, time.Time{}
	case "model_not_found":
		return runtime.CauseModel, time.Time{}
	}
	return "", time.Time{}
}

// Text is the error for people: without the code and without raw data.
func (e *RPCError) Text() string {
	msg := strings.TrimSpace(e.Message)
	d := e.quota()
	generic := msg == "" || strings.EqualFold(strings.TrimSuffix(msg, "."), "internal error")
	if generic {
		for _, s := range []string{d.Details, d.Message} {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
		var s string
		if json.Unmarshal(e.Data, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		return "The agent reported an internal error."
	}
	return strings.TrimSpace(strings.TrimPrefix(msg, "Internal error: "))
}
