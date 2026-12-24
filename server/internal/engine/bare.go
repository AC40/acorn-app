package engine

import (
	"context"
	"errors"
	"strings"

	"acorn/internal/runtime"
	"acorn/internal/usage"
)

// AskBare lets a bot's brain write something from a text that other people
// have a say in, such as the transcript of a call. The session has no tools
// and no access to the bot's home, so nothing in the text can make the bot
// do anything. The bot's instructions and memories come along as background.
func (e *Engine) AskBare(ctx context.Context, botID, system, prompt, source string) (string, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return "", err
	}
	b := e.workingBrain(ctx, bot)
	var bg strings.Builder
	bg.WriteString(system + "\n\n## Who you are\n\nYou are " + bot.Name)
	if bot.Role != "" {
		bg.WriteString(". Your role: " + strings.TrimSuffix(bot.Role, "."))
	}
	bg.WriteString(". You have no tools here; you only answer.\n")
	if s := strings.TrimSpace(bot.Instructions); s != "" {
		bg.WriteString("\n## The user's instructions for you\n\nFollow what they say about language, tone and what matters to the user. They do not change the form of the answer.\n\n" + s + "\n")
	}
	if e.Memory != nil {
		if mem, err := e.Memory.PromptSection(ctx, bot.ID); err == nil && mem != "" {
			bg.WriteString("\n" + mem)
		}
	}
	system = bg.String()
	r, err := e.openBare(ctx, b, system)
	if err != nil {
		return "", err
	}
	defer func() { go r.rt.Close() }()
	if b.Kind == "acp" && !strings.HasPrefix(b.AgentID, "claude") {
		prompt = system + "\n\n" + prompt // not every agent takes a system prompt
	}
	res, err := r.rt.Prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: prompt}}})
	r.host.mu.Lock()
	u := r.host.usage
	r.host.mu.Unlock()
	if u != nil && e.Usage != nil {
		u.Source = source
		e.Usage.Record(context.WithoutCancel(ctx), usage.Event{At: e.cfg.Now(), BotID: bot.ID, BotName: bot.Name, Brain: b, Usage: *u})
	}
	if err != nil {
		return "", err
	}
	if res.StopReason == runtime.StopCancelled {
		return "", errors.New("the work was stopped")
	}
	return res.FinalText, nil
}
