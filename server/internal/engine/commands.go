package engine

import (
	"context"
	"reflect"
	"regexp"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/runtime"
)

func commandsKey(botID string) string { return "bot_commands:" + botID }

type storedCommands struct {
	Harness  string            `json:"harness"`
	Commands []runtime.Command `json:"commands"`
}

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

var slashRE = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9_:.-]*(\s|$)`)

func isSlashCommand(bot domain.Bot, in *input) bool {
	return in.kind == domain.TurnByUser && bot.Brain.Kind == runtime.BrainACP && slashRE.MatchString(in.text)
}
