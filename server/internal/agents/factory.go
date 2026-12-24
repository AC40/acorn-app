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

func (f factory) Supports(b runtime.Brain) bool { return b.Kind == "acp" && b.AgentID != "" }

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
	env := map[string]string{}
	for k, v := range cfg.Env {
		env[k] = v
	}
	home := env["HOME"]
	if home == "" {
		home = r.s.cfg.AgentHome
		env["HOME"] = home
	} else if err := LinkCredentials(r.s.cfg.AgentHome, home); err != nil {
		return "", false, err
	}
	cfg.Env = env
	r.Runtime = acp.New(r.brain, r.s.runtimeOptions(r.brain.AgentID, in, home, env))
	id, resumed, err := r.Runtime.Open(ctx, cfg, host)
	var ae *acp.AuthRequiredError
	if errors.As(err, &ae) {
		r.s.mu.Lock()
		st := r.s.st(r.brain.AgentID)
		st.auth = "required"
		st.methods = ae.Methods
		r.s.mu.Unlock()
		r.s.notify(r.brain.AgentID)
		return "", false, r.s.AuthRequiredError(ctx, r.brain.AgentID)
	}
	if err == nil {
		r.s.markSignedIn(r.brain.AgentID)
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
	if r.Runtime == nil {
		return runtime.TurnResult{}, errors.New("agents: runtime not open")
	}
	res, err := r.Runtime.Prompt(ctx, req)
	var ae *acp.AuthRequiredError
	if errors.As(err, &ae) {
		r.s.mu.Lock()
		r.s.st(r.brain.AgentID).auth = "required"
		r.s.mu.Unlock()
		r.s.notify(r.brain.AgentID)
		return res, r.s.AuthRequiredError(ctx, r.brain.AgentID)
	}
	return res, err
}

func (r *botRuntime) Cancel(ctx context.Context) error {
	if r.Runtime == nil {
		return nil
	}
	return r.Runtime.Cancel(ctx)
}

func (r *botRuntime) SetModel(ctx context.Context, model string, options map[string]string) error {
	if r.Runtime == nil {
		return errors.New("agents: runtime not open")
	}
	return r.Runtime.SetModel(ctx, model, options)
}

func (r *botRuntime) Summarize(ctx context.Context, instructions string) (string, error) {
	if r.Runtime == nil {
		return "", errors.New("agents: runtime not open")
	}
	return r.Runtime.Summarize(ctx, instructions)
}
