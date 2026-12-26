package agents

import (
	"context"
	"errors"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// Factory returns the runtime.Factory for Brain.Kind "acp".
func (s *Service) Factory() runtime.Factory { return factory{s} }

type factory struct{ s *Service }

func (f factory) Supports(b runtime.Brain) bool { return b.Kind == runtime.BrainACP && b.AgentID != "" }

func (f factory) New(b runtime.Brain) (runtime.Runtime, error) {
	if !f.Supports(b) {
		return nil, runtime.ErrUnsupported
	}
	if _, ok := f.s.readInstall(b.AgentID); !ok {
		return nil, notInstalled(b.AgentID)
	}
	return &botRuntime{s: f.s, brain: b}, nil
}

// botRuntime prepares the bot's HOME (credential links), then runs the ACP
// runtime with the agent's install.
type botRuntime struct {
	*acp.Runtime
	s     *Service
	brain runtime.Brain
	// release lets go of the version this runs on.
	release func()
}

func (r *botRuntime) Open(ctx context.Context, cfg runtime.SessionConfig, host runtime.Host) (string, bool, error) {
	in, release, ok := r.s.use(r.brain.AgentID)
	if !ok {
		return "", false, notInstalled(r.brain.AgentID)
	}
	if r.release != nil {
		r.release()
	}
	r.release = release
	home := cfg.Env["HOME"]
	if home == "" {
		return "", false, errors.New("agents: the session has no HOME")
	}
	if err := r.s.prepareHome(home); err != nil {
		return "", false, err
	}
	opts, err := r.s.runtimeOptions(ctx, r.brain.AgentID, in, home, cfg.Env, cfg.Limited)
	if err != nil {
		return "", false, err
	}
	r.Runtime = acp.New(r.brain, opts)
	id, resumed, err := r.Runtime.Open(ctx, cfg, host)
	var ae *acp.AuthRequiredError
	if errors.As(err, &ae) {
		return "", false, r.s.refused(ctx, r.brain.AgentID, ae)
	}
	if err == nil {
		// An open session proves that the sign-in works.
		if r.s.setAuth(r.brain.AgentID, "ok", "") {
			r.s.notify(r.brain.AgentID)
		}
	}
	return id, resumed, err
}

func (r *botRuntime) Close() error {
	if r.release != nil {
		defer r.release()
	}
	if r.Runtime == nil {
		return nil
	}
	return r.Runtime.Close()
}

func (r *botRuntime) Prompt(ctx context.Context, req runtime.PromptRequest) (runtime.TurnResult, error) {
	res, err := r.Runtime.Prompt(ctx, req)
	var ae *acp.AuthRequiredError
	if errors.As(err, &ae) {
		return res, r.s.refused(ctx, r.brain.AgentID, ae)
	}
	return res, err
}
