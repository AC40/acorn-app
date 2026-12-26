package engine

import (
	"context"
	"reflect"
	"regexp"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/runtime"
)

// commandsKey is the setting that keeps the last list a bot's agent sent,
// so that clients have it before the session starts again.
func commandsKey(botID string) string { return "bot_commands:" + botID }

type storedCommands struct {
	Harness  string            `json:"harness"`
	Commands []runtime.Command `json:"commands"`
}

// Commands returns the slash commands of a bot's agent: the last list the
// agent sent for the bot's current brain. Empty for API brains and before
// an agent session has started once.
func (e *Engine) Commands(ctx context.Context, bot domain.Bot) []runtime.Command {
	if bot.Brain.Kind != runtime.BrainACP {
		return []runtime.Command{}
	}
	sc, _ := loadState[storedCommands](ctx, e, commandsKey(bot.ID))
	if sc.Harness != domain.HarnessKey(bot.Brain) {
		return []runtime.Command{}
	}
	return domain.NonNil(sc.Commands)
}

// setCommands stores the list a session sent and tells clients when it
// changed.
func (e *Engine) setCommands(botID, harness string, list []runtime.Command) {
	ctx := context.Background()
	list = domain.NonNil(list)
	old, ok := loadState[storedCommands](ctx, e, commandsKey(botID))
	if ok && old.Harness == harness && reflect.DeepEqual(domain.NonNil(old.Commands), list) {
		return
	}
	e.saveState(ctx, commandsKey(botID), storedCommands{Harness: harness, Commands: list})
	e.Bus.Publish(events.TypeBotCommands, map[string]any{"botId": botID, "commands": list})
}

// slashRE matches a message that is a slash command: "/name" first, then a
// space or the end. "/home/x" is a path, not a command.
var slashRE = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9_:.-]*(\s|$)`)

// isSlashCommand reports whether a user message goes to an agent as a slash
// command, unchanged. Only ACP agents have commands.
func isSlashCommand(bot domain.Bot, in *input) bool {
	return in.kind == domain.TurnByUser && bot.Brain.Kind == runtime.BrainACP && slashRE.MatchString(in.text)
}
