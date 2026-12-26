// Package acorntools is the Acorn tool set every bot gets (memory, bots,
// routines, user, secrets, computer, files). It implements tools.Provider;
// the MCP layer serves the tools at /mcp/bots/{botId}.
package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/appsources"
	"acorn/internal/bots"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/groups"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usage"
)

// Computer runs actions on client devices (computer.Broker).
type Computer interface {
	Devices(ctx context.Context) ([]domain.Device, error)
	Pick(ctx context.Context, ref string) (domain.Device, error)
	DoIn(ctx context.Context, threadID, deviceID, botID, botName, action string, params any, timeout time.Duration) (json.RawMessage, error)
}

// Deps are the services the tools use.
type Deps struct {
	Store     *store.Store
	Engine    *engine.Engine
	Memory    *memory.Service
	Bots      *bots.Service
	Groups    *groups.Service
	Routines  *routines.Service
	Apps      *appsources.Service
	Notify    *notify.Service
	Approvals *approvals.Service
	Computer  Computer
	Files     *files.Manager
	Skills    *skills.Library
	Threads   *threads.Writer
	Usage     *usage.Service
	Limits    *usage.LimitsService // nil = no plan limits in read_usage
	Pages     *pages.Service
	// Extra are the tools that other services own.
	Extra tools.Provider
}

// Provider implements tools.Provider.
type Provider struct{ Deps }

// New returns a provider.
func New(d Deps) *Provider {
	deps.Check("acorntools", d, "Limits")
	return &Provider{Deps: d}
}

var _ tools.Provider = (*Provider)(nil)

// ToolsFor returns the tools of one bot; the set depends on its permissions
// and on what is turned off.
func (p *Provider) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	bot, err := p.Store.Bot(ctx, botID)
	if err != nil {
		return nil, err
	}
	off := features.Off(ctx, p.Store)
	has := func(f string) bool { return !slices.Contains(off, f) }
	var out []tools.Tool
	out = append(append(out, p.memoryTools()...), p.forgetTool())
	if has(features.Routines) {
		out = append(out, p.routineTools(ctx, bot)...)
	}
	out = append(out, p.notifyTool(), p.askTool(), p.secretRequestTool(), p.secretKeepTool(), p.secretsListTool(), p.sharedFilesTool())
	out = append(out, p.historyTools()...)
	if has(features.Skills) {
		out = append(out, p.skillTools()...)
	}
	out = append(out, p.attachTool(has(features.Pages)))
	if has(features.Pages) {
		out = append(out, p.pageTools()...)
		out = append(out, p.pageDataTools()...)
	}
	out = append(out, p.usageTool())
	if bot.Permissions.MessageBots || bot.Permissions.ManageBots {
		out = append(out, p.botTools(bot)...)
	}
	out = append(out, p.groupTools(bot)...)
	if has(features.Tasks) {
		out = append(out, p.taskTools(bot)...)
	}
	if tools.CallOf(ctx).Kind == domain.SessionFront {
		out = append(out, p.workTools()...)
	}
	if bot.Permissions.UseComputer {
		out = append(out, p.computerTools()...)
	}
	more, err := p.Extra.ToolsFor(ctx, botID)
	if err != nil {
		return nil, err
	}
	out = append(out, more...)
	for i := range out {
		out[i] = tools.Bind(out[i])
	}
	return out, nil
}

// What the tools can do (domain.Effect).
var (
	reads     = domain.ToolClass{Effect: domain.Reads, AtOnce: true}
	waits     = domain.ToolClass{Effect: domain.Reads} // for the user, or for another machine
	works     = domain.ToolClass{Effect: domain.Works}
	remembers = domain.ToolClass{Effect: domain.Remembers}
	steers    = domain.ToolClass{Effect: domain.Steers}
	controls  = domain.ToolClass{Effect: domain.Controls}
	deletes   = domain.ToolClass{Effect: domain.Deletes}
)

func jsonResult(v any) tools.Result {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return tools.Error(err.Error())
	}
	return tools.Text(string(b))
}

// handler takes a typed handler; its errors become words for the model.
func handler[T any](fn func(ctx context.Context, call tools.Call, args T) (tools.Result, error)) func(context.Context, tools.Call) (tools.Result, error) {
	return tools.Handle(friendly, fn)
}

func friendly(err error) string {
	if errors.Is(err, store.ErrNotFound) {
		return "Not found. Check the id or name."
	}
	return err.Error()
}
