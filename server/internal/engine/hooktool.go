package engine

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// Some agents do not ask the client before they use a tool: Codex has its own
// sandbox and its own reviewer. Acorn makes it run "acorn hook" before each
// tool instead (agents.codexHooks), and that call ends here, so rules, presets
// and the safety check count for every agent alike.

// ToolCheck is a tool call an agent asks about.
type ToolCheck struct {
	Tool  string // Bash, apply_patch, mcp__server__tool, …
	Input json.RawMessage
	ID    string
	Cwd   string
}

var hookOptions = []runtime.PermissionOption{{ID: "allow", Name: "Allow", Kind: "allow_once"}, {ID: "deny", Name: "Deny", Kind: "reject_once"}}

// CheckTool decides about a tool call of the turn that runs in a session. It
// waits when a person has to decide.
func (e *Engine) CheckTool(ctx context.Context, key string, c ToolCheck) (allowed bool, reason string) {
	a := e.existingActor(key)
	if a == nil {
		return false, "No turn runs in this session."
	}
	a.mu.Lock()
	var h *turnHost
	if a.turn != nil {
		h = a.turn.host
	}
	a.mu.Unlock()
	if h == nil {
		return false, "No turn runs in this session."
	}
	calls := h.hookCalls(c)
	defer func() {
		if !allowed && len(calls) > 0 {
			h.stopped(calls[0])
		}
	}()
	if len(calls) > 0 {
		h.begun(calls[0])
	}
	for _, d := range calls {
		if why := opensShell(d); why != "" {
			return false, why
		}
		dec := h.permit(ctx, d, hookOptions, true)
		if dec.Cancelled {
			return false, "The turn was stopped."
		}
		if dec.OptionID != "allow" {
			if dec.Note != "" {
				return false, dec.Note
			}
			if d.Kind == "execute" && !h.bot.Permissions.Shell {
				return false, "This bot may not run commands. The user can change that in its settings."
			}
			return false, "This action was not allowed, by the user or by a rule of theirs. Do not try to get the same result in another way. Go on with the rest of the work, and say at the end what you could not do."
		}
	}
	return true, ""
}

// begun shows a call in the thread before it is decided: a card stands below
// its step, and the hook can be faster than the agent's own report.
func (h *turnHost) begun(d domain.ToolCallData) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, step := h.steps[d.ToolCallID]; step || d.ToolCallID == "" || h.tools[d.ToolCallID] != nil {
		return
	}
	h.closeText(h.bg(), domain.ItemDone)
	h.tool(h.bg(), hookCall(d, "pending"))
}

// stopped ends the step of a call that was not allowed: Codex itself says
// nothing about a tool that never started.
func (h *turnHost) stopped(d domain.ToolCallData) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.refused == nil {
		h.refused = map[string]bool{}
	}
	h.refused[d.ToolCallID] = true
	if _, step := h.steps[d.ToolCallID]; step {
		return // it shows at its subagent
	}
	h.tool(h.bg(), hookCall(d, "failed"))
}

func hookCall(d domain.ToolCallData, status string) runtime.ToolCall {
	return runtime.ToolCall{ID: d.ToolCallID, Title: d.Title, Kind: d.Kind, Status: status, Input: d.Input,
		Server: domain.Deref(d.Server), Tool: domain.Deref(d.Tool)}
}

// hookCalls turns a call into what Acorn decides about: a patch into one
// entry for each file. No entry means there is nothing to decide.
func (h *turnHost) hookCalls(c ToolCheck) []domain.ToolCallData {
	base := domain.ToolCallData{ToolCallID: c.ID, Status: "pending", Input: c.Input, Locations: []runtime.Location{}}
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(c.Input, &in)
	switch c.Tool {
	case "Bash", "shell", "exec_command":
		base.Kind, base.Title = "execute", in.Command
		return []domain.ToolCallData{base}
	case "apply_patch":
		var out []domain.ToolCallData
		for _, f := range patchFiles(in.Command) {
			if !filepath.IsAbs(f.path) {
				f.path = filepath.Join(c.Cwd, f.path)
			}
			d := base
			d.Kind, d.Title = f.kind, f.verb+" "+f.path
			d.Input = domain.MustJSON(map[string]string{"path": f.path, "patch": in.Command})
			out = append(out, d)
		}
		if out == nil { // not a patch Acorn can read
			base.Kind, base.Title = "edit", "Change files"
			out = []domain.ToolCallData{base}
		}
		return out
	}
	rest, isMCP := strings.CutPrefix(c.Tool, "mcp__")
	if !isMCP {
		return nil // plans, pictures, helpers of the agent: they do nothing by themselves
	}
	server, tool, _ := strings.Cut(rest, "__")
	if server == "acorn" || h.a.e.isGatewayServer(h.bg(), h.bot, server) || h.a.e.isGatewayServer(h.bg(), h.bot, strings.ReplaceAll(server, "_", "-")) {
		return nil // these ask for themselves
	}
	base.Kind, base.Title, base.Server, base.Tool = "mcp", tool, domain.Ptr(server), domain.Ptr(tool)
	return []domain.ToolCallData{base}
}

type patchFile struct{ kind, verb, path string }

// patchFiles lists the files a Codex patch touches.
func patchFiles(patch string) []patchFile {
	var out []patchFile
	for _, line := range strings.Split(patch, "\n") {
		for _, p := range []struct{ prefix, kind, verb string }{
			{"*** Add File: ", "edit", "Write"}, {"*** Update File: ", "edit", "Change"},
			{"*** Delete File: ", "delete", "Delete"}, {"*** Move to: ", "edit", "Write"},
		} {
			if path, ok := strings.CutPrefix(strings.TrimSpace(line), p.prefix); ok {
				out = append(out, patchFile{p.kind, p.verb, strings.TrimSpace(path)})
			}
		}
	}
	return out
}

// opensShell stops a command that would open a shell to type into: Codex does
// not ask again for what is typed.
func opensShell(d domain.ToolCallData) string {
	if d.Kind == "execute" && approvals.OpensShell(previewOf(d)) {
		return "Do not open an interactive shell or interpreter. Run each command on its own."
	}
	return ""
}
