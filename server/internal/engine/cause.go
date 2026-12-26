package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/usage"
)

// failure is why a brain could not do a turn.
type failure struct {
	cause    string    // domain.Cause…
	resetsAt time.Time // when a limit starts again (zero = not known)
}

// codeCauses are the causes behind the codes of runtime.UserError.
var codeCauses = map[string]string{
	"agent_auth_required":      domain.CauseSignedOut,
	"agent_not_installed":      domain.CauseNotInstalled,
	"agent_not_found":          domain.CauseNotInstalled,
	"provider_not_configured":  domain.CauseKey,
	"provider_disabled":        domain.CauseKey,
	"provider_auth":            domain.CauseKey,
	"provider_quota":           domain.CauseLimit,
	"provider_rate_limited":    domain.CauseDown,
	"provider_model_not_found": domain.CauseModel,
}

// limitWords and downWords are for agents that only send a text.
var (
	limitWords = []string{"usage limit", "session limit", "weekly limit", "hit your limit", "quota exceeded", "exceeded your current quota",
		"out of credits", "insufficient credits", "credit balance is too low"}
	downWords = []string{"overloaded", "service unavailable", "bad gateway", "gateway timeout", "connection refused", "connection reset",
		"connection closed", "fetch failed", "econnrefused", "econnreset", "etimedout", "enotfound", "no such host", "http 529", "http 503", "http 502",
		"api error: 5"}
)

// classify finds the cause of an error of a brain.
func (e *Engine) classify(ctx context.Context, err error, b domain.Brain) failure {
	f := failure{cause: e.causeOf(err, b)}
	var ce runtime.CauseError
	if errors.As(err, &ce) {
		_, f.resetsAt = ce.Cause()
	}
	if f.cause != domain.CauseLimit {
		return failure{cause: f.cause}
	}
	now := e.cfg.Now()
	if f.resetsAt.IsZero() && e.cfg.LimitReset != nil {
		if at := e.cfg.LimitReset(ctx, b); at != nil {
			f.resetsAt = at.UTC()
		}
	}
	if !f.resetsAt.After(now) {
		f.resetsAt = time.Time{} // over already, or an old reading: not known
	}
	return f
}

func (e *Engine) causeOf(err error, b domain.Brain) string {
	var ce runtime.CauseError
	if errors.As(err, &ce) {
		if c, _ := ce.Cause(); c != "" {
			return c // the runtime's names are the ones of domain
		}
	}
	var ue runtime.UserError
	if errors.As(err, &ue) {
		if c := codeCauses[ue.UserCode()]; c != "" {
			return c
		}
	}
	if errors.Is(err, ErrNoRuntime) {
		if b.Kind == runtime.BrainAPI {
			return domain.CauseKey
		}
		return domain.CauseNotInstalled
	}
	text := strings.ToLower(err.Error())
	for _, w := range limitWords {
		if strings.Contains(text, w) {
			return domain.CauseLimit
		}
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded) {
		return domain.CauseDown
	}
	for _, w := range downWords {
		if strings.Contains(text, w) {
			return domain.CauseDown
		}
	}
	return domain.CauseUnknown
}

// sourceOf names the agent or the provider of a brain.
func (e *Engine) sourceOf(ctx context.Context, b domain.Brain) domain.BrainSource {
	s := domain.BrainSource{Kind: "agent", ID: b.AgentID, Name: usage.AgentName(b.AgentID)}
	if b.Kind == runtime.BrainAPI {
		s = domain.BrainSource{Kind: "provider", ID: b.Provider, Name: usage.ProviderName(b.Provider)}
	}
	if s.Name == s.ID && e.cfg.SourceName != nil {
		if n := e.cfg.SourceName(ctx, b.Kind, s.ID); n != "" {
			s.Name = n
		}
	}
	return s
}

// brainName names a brain in a sentence: "Claude (opus)".
func (e *Engine) brainName(ctx context.Context, b domain.Brain) string {
	n := e.sourceOf(ctx, b).Name
	if b.Model != "" {
		return n + " (" + b.Model + ")"
	}
	return n
}
