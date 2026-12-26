package engine

import (
	"context"

	"acorn/internal/domain"
	"acorn/internal/threads"
)

// PostLimit says in a bot's thread what a limit did to its programs, and
// keeps a line for the bot's session.
func (e *Engine) PostLimit(ctx context.Context, botID, code, text, forBot string) error {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return err
	}
	e.TellLater(ctx, botID, forBot)
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &text, Data: domain.MustJSON(domain.SystemData{Level: "warning", Code: &code})}
	return e.Writer.Create(ctx, &it)
}
