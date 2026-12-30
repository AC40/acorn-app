package engine

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

type ToolCheck struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input"`
	ID    string          `json:"id"`
	Cwd   string          `json:"cwd"`
}

var hookOptions = []runtime.PermissionOption{{ID: "allow", Name: "Allow", Kind: "allow_once"}, {ID: "deny", Name: "Deny", Kind: "reject_once"}}

func (e *Engine) CheckTool(ctx context.Context, s domain.Session, c ToolCheck) (allowed bool, reason string) {
	a := e.existingActor(s)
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
		return
	}
	h.tool(h.bg(), hookCall(d, "failed"))
}

func hookCall(d domain.ToolCallData, status string) runtime.ToolCall {
	return runtime.ToolCall{ID: d.ToolCallID, Title: d.Title, Kind: d.Kind, Status: status, Input: d.Input,
		Server: domain.Deref(d.Server), Tool: domain.Deref(d.Tool)}
}

// harmlessTools are the tools of Codex that do nothing by themselves: plans,
// waiting, looking at a picture, talking to the user. The tools of its
// subagents ask on their own. Any other name is checked, because an update of
// Codex can bring a tool that runs commands or changes files.
var harmlessTools = map[string]bool{
	"update_plan": true, "view_image": true, "tool_search": true,
	"get_goal": true, "create_goal": true, "update_goal": true,
	"current_time": true, "sleep": true, "environment_info": true, "wait_for_environment": true,
	"get_context_remaining": true, "new_context": true,
	"request_user_input": true, "request_permissions": true, "send_message_to_user_async": true,
	"list_mcp_resources": true, "list_mcp_resource_templates": true, "list_available_plugins_to_install": true,
	"spawn_agent": true, "send_input": true, "send_message": true, "followup_task": true, "resume_agent": true, "interrupt_agent": true,
	"wait": true, "wait_agent": true, "close_agent": true, "list_agents": true, "list_agent_models": true,
}

func (h *turnHost) hookCalls(c ToolCheck) []domain.ToolCallData {
	base := domain.ToolCallData{ToolCallID: c.ID, Status: "pending", Input: c.Input, Locations: []runtime.Location{}}
	var in struct {
		Command string `json:"command"`
		Chars   string `json:"chars"`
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
		if out == nil {
			base.Kind, base.Title = "edit", "Change files"
			out = []domain.ToolCallData{base}
		}
		return out
	}
	server, tool := "", ""
	if strings.HasPrefix(c.Tool, "mcp__") {
		server, tool = h.hookServer(c.Tool)
	}
	if server == "" {
		if harmlessTools[c.Tool] || c.Tool == "write_stdin" && in.Chars == "" {
			return nil
		}
		if _, known := h.a.e.newTools.LoadOrStore(c.Tool, true); !known {
			h.a.e.Log.Warn("engine: an agent uses a tool that Acorn does not know; it is checked like any action", "tool", c.Tool)
		}
		base.Kind, base.Title, base.Tool = "other", "Use the tool "+c.Tool, &c.Tool
		return []domain.ToolCallData{base}
	}
	if server == "acorn" || h.a.e.isGatewayServer(h.bg(), h.bot, server) || h.a.e.isGatewayServer(h.bg(), h.bot, strings.ReplaceAll(server, "_", "-")) {
		return nil
	}
	base.Kind, base.Title, base.Server, base.Tool = "mcp", tool, domain.Ptr(server), domain.Ptr(tool)
	return []domain.ToolCallData{base}
}

func (h *turnHost) hookServer(name string) (server, tool string) {
	servers, err := h.a.e.mcpServers(h.bg(), h.bot, h.a.Session)
	if err != nil {
		h.a.e.Log.Error("engine: read the servers of a session", "bot", h.bot.ID, "err", err)
	}
	for _, s := range servers {
		if s.Name = strings.ReplaceAll(s.Name, "-", "_"); !slices.ContainsFunc(servers, func(x runtime.MCPServer) bool { return x.Name == s.Name }) {
			servers = append(servers, s)
		}
	}
	return runtime.MCPTool(name, servers)
}

type patchFile struct{ kind, verb, path string }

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

func opensShell(d domain.ToolCallData) string {
	if d.Kind == "execute" && approvals.OpensShell(d.Subject()) {
		return "Do not open an interactive shell or interpreter. Run each command on its own."
	}
	return ""
}
