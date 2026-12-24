package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/runtime"
	"acorn/internal/usertz"
)

// Kept is a feature whose routines Acorn keeps itself (package chief). Their
// runs get a session with the tools of Acorn only and a short system prompt:
// they need no shell and no guide to the rest of Acorn, which costs more than
// the work itself.
type Kept interface {
	// SessionPrompt is what a run has to know about its work.
	SessionPrompt(ctx context.Context, botID string) string
	// RunContext is what Acorn knows and this run needs; it stands in front
	// of the routine's prompt. "" = nothing.
	RunContext(ctx context.Context, bot domain.Bot, r domain.Routine, turnID string) string
	// ChatNews is what the runs changed since the last message of the user
	// in the chat, and whose words it holds. fresh: the session is new.
	ChatNews(ctx context.Context, botID string, fresh bool) (text string, from []string)
	// Reported is called with the answer of a run that the user will read,
	// and returns it as they get it.
	Reported(ctx context.Context, botID string, r domain.Routine, text string) string
	// Answered is called with what the bot wrote to the user in their chat.
	Answered(ctx context.Context, botID, text string)
}

func (e *Engine) isKept(r *domain.Routine) bool {
	return r != nil && r.CreatedBy == domain.CreatedByChief && e.cfg.Kept != nil
}

// keptConfig makes the session of a run beside the chat that of a kept one.
func (e *Engine) keptConfig(ctx context.Context, cfg *runtime.SessionConfig, bot domain.Bot, routineID string) {
	if routineID == "" {
		return
	}
	r, err := e.Store.Routine(ctx, routineID)
	if err != nil || !e.isKept(&r) {
		return
	}
	loc := usertz.Location(ctx, e.Store)
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, a bot in Acorn, a self-hosted home for bots. Each message starts with the current date and time in the user's time zone, %s. A line in square brackets is from Acorn.\n", bot.Name, usertz.Label(loc))
	if s := strings.TrimSpace(bot.Instructions); s != "" {
		b.WriteString("\n## What the user wants from you\n\n" + s + "\n")
	}
	b.WriteString("\n" + e.cfg.Kept.SessionPrompt(ctx, bot.ID))
	if e.Memory != nil {
		if mem, err := e.Memory.PromptSection(ctx, bot.ID); err == nil && mem != "" {
			b.WriteString("\n" + mem)
		}
	}
	cfg.SystemPrompt, cfg.Lean = b.String(), true
	// Only Acorn's own tools: no connection of the bot either.
	for _, m := range cfg.MCPServers {
		if m.Name == "acorn" {
			cfg.MCPServers = []runtime.MCPServer{m}
			break
		}
	}
}

// keptHeader starts the message of a kept run.
func (e *Engine) keptHeader(ctx context.Context, bot domain.Bot, in *input, clock string) string {
	return "[" + clock + "]\n\n" + e.cfg.Kept.RunContext(ctx, bot, *in.routine, in.runTurn)
}

// addKeptNews puts what the kept runs changed in front of a message of the
// user: the chat's session goes on for days and would answer from old facts.
func (a *actor) addKeptNews(ctx context.Context, bot domain.Bot, in *input, blocks []runtime.ContentBlock) []runtime.ContentBlock {
	if a.e.cfg.Kept == nil || !a.isChat() || in.kind != triggerUser || in.source != nil || isSlashCommand(bot, in) || len(blocks) == 0 {
		return blocks
	}
	text, from := a.e.cfg.Kept.ChatNews(ctx, bot.ID, !a.rtHolds)
	if a.e.Approvals != nil {
		for _, f := range from {
			a.e.Approvals.MarkSession(ctx, a.key, outside.Source{Kind: "mail", Label: f, BotID: bot.ID, TurnID: in.runTurn})
		}
	}
	if text == "" {
		return blocks
	}
	out := slices.Clone(blocks)
	out[0].Text = text + out[0].Text
	return out
}

// SetKept sets the feature that keeps routines, before Start.
func (e *Engine) SetKept(k Kept) { e.cfg.Kept = k }
