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

type Kept interface {
	SessionPrompt(ctx context.Context, botID string) string
	RunContext(ctx context.Context, bot domain.Bot, r domain.Routine, turnID string) (string, error)
	ChatNews(ctx context.Context, botID string, fresh bool) (text string, from []outside.Source)
	Reported(ctx context.Context, botID string, r domain.Routine, text string) string
	Answered(ctx context.Context, botID, text string)
}

func (e *Engine) isKept(r *domain.Routine) bool {
	return r != nil && r.CreatedBy == domain.CreatedByChief && e.cfg.Kept != nil
}

func (e *Engine) keptConfig(ctx context.Context, cfg *runtime.SessionConfig, bot domain.Bot, routineID string) error {
	r, err := e.Store.Routine(ctx, routineID)
	if err != nil {
		return err
	}
	if !e.isKept(&r) {
		return nil
	}
	loc := usertz.Location(ctx, e.Store)
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, a bot in Acorn, a self-hosted home for bots. Each message starts with the current date and time in the user's time zone, %s. A line in square brackets is from Acorn.\n", bot.Name, usertz.Label(loc))
	if s := strings.TrimSpace(bot.Instructions); s != "" {
		b.WriteString("\n## What the user wants from you\n\n" + s + "\n")
	}
	b.WriteString("\n" + e.cfg.Kept.SessionPrompt(ctx, bot.ID))
	if mem, err := e.Memory.PromptSection(ctx, bot.ID); err == nil && mem != "" {
		b.WriteString("\n" + mem)
	}
	cfg.SystemPrompt, cfg.Lean = b.String(), true
	for _, m := range cfg.MCPServers {
		if m.Name == "acorn" {
			cfg.MCPServers = []runtime.MCPServer{m}
			break
		}
	}
	return nil
}

func (a *actor) addKeptNews(ctx context.Context, bot domain.Bot, in *input, blocks []runtime.ContentBlock) []runtime.ContentBlock {
	if a.e.cfg.Kept == nil || !a.isChat() || in.kind != domain.TurnByUser || in.source != nil || isSlashCommand(bot, in) || len(blocks) == 0 {
		return blocks
	}
	text, from := a.e.cfg.Kept.ChatNews(ctx, bot.ID, !a.rtHolds)
	for _, src := range from {
		src.BotID, src.TurnID = bot.ID, in.runTurn
		a.e.Approvals.MarkSession(ctx, a.Session, src)
	}
	if text == "" {
		return blocks
	}
	out := slices.Clone(blocks)
	out[0].Text = text + out[0].Text
	return out
}
