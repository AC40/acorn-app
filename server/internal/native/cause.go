package native

import (
	"strings"
	"time"

	"acorn/internal/runtime"
)

var _ runtime.CauseError = (*APIError)(nil)

// outOfCredit says that the account behind the key has no credit or has
// reached its spending limit. Waiting a moment does not help then.
func (e *APIError) outOfCredit() bool {
	if e.Status == 402 {
		return true
	}
	for _, s := range []string{e.Type, e.Code} {
		switch s {
		case "insufficient_quota", "billing_hard_limit_reached", "billing_error", "insufficient_credits":
			return true
		}
	}
	m := strings.ToLower(e.Message)
	return e.Status >= 400 && e.Status < 500 && (strings.Contains(m, "credit balance is too low") || strings.Contains(m, "exceeded your current quota"))
}

// Cause implements runtime.CauseError.
func (e *APIError) Cause() (string, time.Time) {
	switch e.UserCode() {
	case "provider_quota":
		return runtime.CauseLimit, time.Time{}
	case "provider_auth":
		return runtime.CauseKey, time.Time{}
	case "provider_model_not_found":
		return runtime.CauseModel, time.Time{}
	}
	if e.Status == 408 || e.Status == 429 || e.Status == 529 || e.Status >= 500 {
		return runtime.CauseDown, time.Time{}
	}
	return "", time.Time{}
}
