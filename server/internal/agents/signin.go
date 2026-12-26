package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// Whether an agent is signed in, and the ways in and out.

// refused records that the agent wants another sign-in, and returns the error
// for people.
func (s *Service) refused(ctx context.Context, id string, ae *acp.AuthRequiredError) *runtime.Problem {
	why := reasonOf(ae)
	s.mu.Lock()
	s.st(id).methods = ae.Methods
	s.mu.Unlock()
	s.setAuth(id, "required", why)
	s.notify(id)
	name := s.DisplayName(ctx, id)
	if why != "" {
		return &runtime.Problem{Code: "agent_auth_required", Status: 409,
			Message: name + " won't start: " + why,
			Hint:    "Switch this bot to another brain, or sign in to " + name + " with another account in Settings › Brains."}
	}
	return &runtime.Problem{Code: "agent_auth_required", Status: 409,
		Message: name + " isn't signed in on the server.",
		Hint:    "Open Settings › Brains and sign in, or switch this bot to another brain."}
}

// reasonOf is the agent's own explanation why it does not take the sign-in
// (for example that it no longer serves this kind of account), or "" for a
// bare "authentication required".
func reasonOf(ae *acp.AuthRequiredError) string {
	if errors.Is(ae, acp.ErrSignedOut) || len(ae.Err.Error()) <= 60 {
		return ""
	}
	return ae.Err.Error()
}

// credNewerThan reports whether a credential file of the agent changed after t.
func (s *Service) credNewerThan(id string, t time.Time) bool {
	for _, f := range profiles[id].CredFiles {
		if st, err := os.Stat(filepath.Join(s.cfg.AgentHome, f)); err == nil && st.ModTime().After(t) {
			return true
		}
	}
	return false
}

// setAuth records what the agent itself just showed about its sign-in, and
// what the apps show as its last error. The time belongs to it: only a
// credential file that is written later can say something else (see info).
func (s *Service) setAuth(id, auth, lastError string) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st(id)
	changed = st.auth != auth || st.lastError != lastError
	st.auth, st.authCheckedAt, st.lastError = auth, time.Now(), lastError
	return changed
}

// looksSignedIn checks credential files and env keys, without starting the
// agent. A "no" means nothing: not every agent has files that Acorn knows.
func (s *Service) looksSignedIn(id string) bool {
	p := profiles[id]
	return p.hasCredentials(s.cfg.AgentHome) || slices.ContainsFunc(p.EnvKeys, func(k string) bool {
		return strings.TrimSpace(os.Getenv(k)) != ""
	})
}

// StartLogin starts a sign-in flow for the agent in a PTY on the server.
// methodID picks an ACP auth method; "" picks the best one.
func (s *Service) StartLogin(ctx context.Context, agentID, methodID string) (domain.LoginFlow, error) {
	if _, ok := s.find(ctx, agentID); !ok {
		return domain.LoginFlow{}, notFound(agentID)
	}
	if s.cfg.Hosted && agentID == claudeAgent {
		// Anthropic lets nobody offer the Claude subscription sign-in in a
		// product for others (code.claude.com/docs/en/legal-and-compliance).
		return domain.LoginFlow{}, &runtime.Problem{Code: "login_not_offered", Message: "A hosted Acorn cannot sign in to a Claude subscription.",
			Hint: "Add an Anthropic API key under Settings › Brains, and choose it as the brain of your bots.", Status: 403}
	}
	in, release, ok := s.use(agentID)
	if !ok {
		return domain.LoginFlow{}, notInstalled(agentID)
	}
	spec, err := s.loginSpec(in, methodID, s.authMethods(ctx, in))
	if err != nil {
		release()
		return domain.LoginFlow{}, err
	}
	p, err := s.logins.start(agentID, *spec, func(f domain.LoginFlow) {
		release()
		s.afterLogin(agentID, f)
	})
	if err != nil {
		release()
		return domain.LoginFlow{}, loginFailed(err)
	}
	return p.snapshot(), nil
}

func loginFailed(err error) error {
	return &runtime.Problem{Code: "login_failed", Message: "Could not start the sign-in.", Hint: err.Error()}
}

// authMethods returns the agent's sign-in methods, and starts it once to learn
// them when no probe has.
func (s *Service) authMethods(ctx context.Context, in *install) []acp.AuthMethod {
	s.mu.Lock()
	methods := s.st(in.ID).methods
	s.mu.Unlock()
	if methods != nil {
		return methods
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	a, err := s.startAgent(ctx, in, s.cfg.AgentHome, s.agentDir(in.ID), nil)
	if err != nil {
		return nil // the sign-in may work without them
	}
	defer a.Close()
	s.mu.Lock()
	s.st(in.ID).methods = a.Init.AuthMethods
	s.mu.Unlock()
	return a.Init.AuthMethods
}

// loginSpec picks the command that signs in: the method that was asked for,
// else what the profile knows, else the agent's best terminal method.
func (s *Service) loginSpec(in *install, methodID string, methods []acp.AuthMethod) (*loginSpec, error) {
	prof, home := profiles[in.ID], s.cfg.AgentHome
	var method *acp.AuthMethod
	if methodID != "" {
		i := slices.IndexFunc(methods, func(m acp.AuthMethod) bool { return m.ID == methodID })
		if i < 0 {
			return nil, &runtime.Problem{Code: "login_method_not_found", Message: "This agent has no sign-in method " + methodID + ".", Status: 400}
		}
		method = &methods[i]
	}
	var spec *loginSpec
	if prof.Login != nil && (method == nil || !method.IsTerminal()) {
		var err error
		if spec, err = prof.Login(in, home); err != nil {
			return nil, loginFailed(err)
		}
	}
	if spec != nil {
		spec.Env = append(s.agentEnv(in, home), spec.Env...)
	} else {
		if method == nil {
			method = prof.bestTerminal(methods)
		}
		switch {
		case method == nil:
			return nil, &runtime.Problem{Code: "login_unsupported", Message: "This agent has no sign-in that can run on the server.", Hint: "Sign in on the server with the agent's own CLI, or give it an API key in the server environment.", Status: 400}
		case !method.IsTerminal():
			return nil, &runtime.Problem{Code: "login_unsupported", Message: "The sign-in method “" + method.Name + "” cannot run on the server.", Hint: "Pick another method, or set the agent's API key in the server environment.", Status: 400}
		}
		cmd, args, env := method.TerminalCommand()
		if cmd == "" {
			cmd, args = in.Command, slices.Concat(in.Args, args)
		}
		spec = &loginSpec{Command: cmd, Args: args, Env: s.agentEnv(in, home, env)}
	}
	spec.Dir, spec.Check = home, prof.credChanged(home)
	return spec, nil
}

func (s *Service) afterLogin(agentID string, f domain.LoginFlow) {
	if f.State != domain.LoginSucceeded {
		return
	}
	s.setAuth(agentID, "ok", "")
	s.notify(agentID)
	s.background(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
		defer cancel()
		_, _ = s.probe(ctx, agentID)
	})
}

// Login returns a login flow.
func (s *Service) Login(id string) (domain.LoginFlow, error) {
	p, err := s.logins.get(id)
	if err != nil {
		return domain.LoginFlow{}, err
	}
	return p.snapshot(), nil
}

// LoginInput writes a line (e.g. a pasted code) to the flow's terminal.
func (s *Service) LoginInput(id, text string) error {
	p, err := s.logins.get(id)
	if err != nil {
		return err
	}
	return p.input(text)
}

// CancelLogin stops a flow.
func (s *Service) CancelLogin(id string) error {
	p, err := s.logins.get(id)
	if err != nil {
		return err
	}
	p.finish(domain.LoginCancelled, "Sign-in cancelled.")
	<-p.exited
	return nil
}

// Logout signs the agent out (in the agent home, so every bot).
func (s *Service) Logout(ctx context.Context, agentID string) error {
	if _, ok := s.find(ctx, agentID); !ok {
		return notFound(agentID)
	}
	in, ok := s.readInstall(agentID)
	if !ok {
		return notInstalled(agentID)
	}
	if err := s.signOut(ctx, in); err != nil {
		return &runtime.Problem{Code: "logout_failed", Message: "Could not sign out.", Hint: err.Error()}
	}
	_ = os.Remove(filepath.Join(s.agentDir(agentID), "models.json"))
	s.mu.Lock()
	s.st(agentID).models = nil
	s.mu.Unlock()
	s.setAuth(agentID, "required", "")
	s.notify(agentID)
	return nil
}

func (s *Service) signOut(ctx context.Context, in *install) error {
	prof, home := profiles[in.ID], s.cfg.AgentHome
	if len(prof.LogoutFiles) > 0 {
		for _, f := range prof.LogoutFiles {
			if err := os.Remove(filepath.Join(home, f)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	}
	if prof.Logout != nil {
		if spec := prof.Logout(in); spec != nil {
			return run(ctx, s.agentEnv(in, home), home, spec.Command, spec.Args...)
		}
	}
	ictx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	a, err := s.startAgent(ictx, in, home, s.agentDir(in.ID), nil)
	if err != nil {
		return err
	}
	defer a.Close()
	if a.Init.AgentCapabilities.Auth.Logout == nil {
		return errors.New("this agent cannot sign out from Acorn; sign out with its own CLI on the server")
	}
	return a.Call(ictx, "logout", map[string]any{}, nil)
}
