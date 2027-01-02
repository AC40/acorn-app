package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/usage"
)

type brainDidNotStart struct{ err error }

func (b *brainDidNotStart) Error() string { return b.err.Error() }
func (b *brainDidNotStart) Unwrap() error { return b.err }

type failure struct {
	cause      string
	resetsAt   time.Time
	ofOnlyABot bool
}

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

var (
	limitWords = []string{"usage limit", "session limit", "weekly limit", "hit your limit", "quota exceeded", "exceeded your current quota",
		"out of credits", "insufficient credits", "credit balance is too low"}
	downWords = []string{"overloaded", "service unavailable", "bad gateway", "gateway timeout", "connection refused", "connection reset",
		"connection closed", "fetch failed", "econnrefused", "econnreset", "etimedout", "enotfound", "no such host", "http 529", "http 503", "http 502",
		"api error: 5"}
)

func (e *Engine) classify(ctx context.Context, err error, b domain.Brain) failure {
	cause, ofOnlyABot := e.causeOf(err, b)
	f := failure{cause: cause}
	var ce runtime.CauseError
	if errors.As(err, &ce) {
		_, f.resetsAt = ce.Cause()
	}
	if f.cause != domain.CauseLimit {
		return failure{cause: f.cause, ofOnlyABot: ofOnlyABot}
	}
	now := e.cfg.Now()
	if f.resetsAt.IsZero() && e.cfg.LimitReset != nil {
		if at := e.cfg.LimitReset(ctx, b); at != nil {
			f.resetsAt = at.UTC()
		}
	}
	if !f.resetsAt.After(now) {
		f.resetsAt = time.Time{}
	}
	return f
}

func (e *Engine) causeOf(err error, b domain.Brain) (cause string, ofOnlyABot bool) {
	var ce runtime.CauseError
	if errors.As(err, &ce) {
		if c, _ := ce.Cause(); c != "" {
			return c, false
		}
	}
	var ue runtime.UserError
	if errors.As(err, &ue) {
		if c := codeCauses[ue.UserCode()]; c != "" {
			return c, false
		}
	}
	if errors.Is(err, ErrNoRuntime) {
		if b.Kind == runtime.BrainAPI {
			return domain.CauseKey, false
		}
		return domain.CauseNotInstalled, false
	}
	text := strings.ToLower(err.Error())
	for _, w := range limitWords {
		if strings.Contains(text, w) {
			return domain.CauseLimit, false
		}
	}
	var notStarted *brainDidNotStart
	var ended *acp.ProcessError
	if errors.As(err, &notStarted) || errors.As(err, &ended) || errors.Is(err, acp.ErrClosed) {
		return domain.CauseDown, true
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded) {
		return domain.CauseDown, false
	}
	for _, w := range downWords {
		if strings.Contains(text, w) {
			return domain.CauseDown, false
		}
	}
	return domain.CauseUnknown, false
}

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

func (e *Engine) brainName(ctx context.Context, b domain.Brain) string {
	n := e.sourceOf(ctx, b).Name
	if b.Model != "" {
		return n + " (" + b.Model + ")"
	}
	return n
}
