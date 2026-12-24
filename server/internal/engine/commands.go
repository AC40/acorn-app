package engine

import (
	"context"
	"encoding/json"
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
	if bot.Brain.Kind != "acp" {
		return []runtime.Command{}
	}
	raw, err := e.Store.Setting(ctx, commandsKey(bot.ID))
	if err != nil || raw == "" {
		return []runtime.Command{}
	}
	var sc storedCommands
	if json.Unmarshal([]byte(raw), &sc) != nil || sc.Harness != domain.HarnessKey(bot.Brain) {
		return []runtime.Command{}
	}
	return domain.NonNil(sc.Commands)
}

// setCommands stores the list a session sent and tells clients when it
// changed.
func (e *Engine) setCommands(botID, harness string, list []runtime.Command) {
	ctx := context.Background()
	list = domain.NonNil(list)
	if raw, _ := e.Store.Setting(ctx, commandsKey(botID)); raw != "" {
		var old storedCommands
		if json.Unmarshal([]byte(raw), &old) == nil && old.Harness == harness && reflect.DeepEqual(domain.NonNil(old.Commands), list) {
			return
		}
	}
	b, err := json.Marshal(storedCommands{Harness: harness, Commands: list})
	if err != nil {
		return
	}
	if err := e.Store.SetSetting(ctx, commandsKey(botID), string(b)); err != nil {
		e.Log.Warn("engine: store agent commands", "bot", botID, "err", err)
	}
	e.Bus.Publish(events.TypeBotCommands, map[string]any{"botId": botID, "commands": list})
}

// slashRE matches a message that is a slash command: "/name" first, then a
// space or the end. "/home/x" is a path, not a command.
var slashRE = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9_:.-]*(\s|$)`)

// isSlashCommand reports whether a user message goes to an agent as a slash
// command, unchanged. Only ACP agents have commands.
func isSlashCommand(bot domain.Bot, in *input) bool {
	return in.kind == triggerUser && bot.Brain.Kind == "acp" && slashRE.MatchString(in.text)
}
