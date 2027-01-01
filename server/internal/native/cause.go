package native

import (
	"errors"
	"slices"
	"strings"
	"time"

	"acorn/internal/runtime"
)

var _ runtime.CauseError = (*APIError)(nil)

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

var tooLongWords = []string{
	"prompt is too long",
	"exceed context limit",
	"maximum context length",
	"exceeds the context window",
	"exceeds the maximum number of tokens allowed",
}

func contextTooLong(err error) bool {
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	m := strings.ToLower(e.Message)
	return e.Code == "context_length_exceeded" || slices.ContainsFunc(tooLongWords, func(w string) bool { return strings.Contains(m, w) })
}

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
