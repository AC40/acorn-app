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

type Computer interface {
	Devices(ctx context.Context) ([]domain.Device, error)
	Pick(ctx context.Context, ref string) (domain.Device, error)
	DoIn(ctx context.Context, threadID, deviceID, botID, botName, action string, params any, timeout time.Duration) (json.RawMessage, error)
}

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
	Limits    *usage.LimitsService
	Pages     *pages.Service
	Extra     tools.Provider
}

type Provider struct {
	Deps
	seen seenApps
}

func New(d Deps) *Provider {
	deps.Check("acorntools", d, "Limits")
	return &Provider{Deps: d}
}

var _ tools.Provider = (*Provider)(nil)

func (p *Provider) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	bot, err := p.Store.Bot(ctx, botID)
	if err != nil {
		return nil, err
	}
	off := features.Off(ctx, p.Store)
	has := func(f string) bool { return !slices.Contains(off, f) }
	var out []tools.Tool
	out = append(out, p.memoryTool())
	if has(features.Routines) {
		out = append(out, p.routineTools(ctx, bot)...)
	}
	out = append(out, p.notifyTool(), p.askTool(), p.secretRequestTool(), p.secretsListTool(), p.goneTool())
	out = append(out, p.historyTools()...)
	if has(features.Skills) {
		out = append(out, p.skillTools()...)
	}
	out = append(out, p.attachTool(has(features.Pages)))
	if has(features.Pages) {
		out = append(out, p.pageTools()...)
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
	hidden := hiddenIn[tools.CallOf(ctx).Kind]
	for i := range out {
		out[i] = tools.Bind(out[i])
		out[i].Unlisted = out[i].Unlisted || slices.Contains(hidden, out[i].Name)
	}
	return out, nil
}

var hiddenIn = map[domain.SessionKind][]string{
	domain.SessionRoutine: {"routine_create", "routine_suggest", "ask_user"},
	domain.SessionTask:    {"task_start"},
}

var (
	reads     = domain.ToolClass{Effect: domain.Reads, AtOnce: true}
	waits     = domain.ToolClass{Effect: domain.Reads}
	works     = domain.ToolClass{Effect: domain.Works}
	remembers = domain.ToolClass{Effect: domain.Remembers}
	steers    = domain.ToolClass{Effect: domain.Steers}
	regroups  = domain.ToolClass{Effect: domain.Steers, AsksUnlessAutonomous: true}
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

func handler[T any](fn func(ctx context.Context, call tools.Call, args T) (tools.Result, error)) func(context.Context, tools.Call) (tools.Result, error) {
	return tools.Handle(friendly, fn)
}

func friendly(err error) string {
	if errors.Is(err, store.ErrNotFound) {
		return "Not found. Check the id or name."
	}
	return err.Error()
}
