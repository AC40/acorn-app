package app

import (
	"context"
	"net"
	"strconv"

	"acorn/internal/apple"
	"acorn/internal/engine"
	"acorn/internal/meetings"
	"acorn/internal/voice"
)

// newMeetings makes the meetings feature.
func (a *App) newMeetings(eng *engine.Ref) *meetings.Service {
	port := 7777
	if _, p, err := net.SplitHostPort(a.Opts.Addr); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			port = n
		}
	}
	return meetings.New(meetings.Deps{Store: a.Store, Bus: a.Bus, Writer: a.Writer, Speech: voice.NewScribe(a.Store), DataDir: a.Opts.DataDir, Port: port, Log: a.Opts.Log, Engine: eng,
		Notify: func(ctx context.Context, botID, title, body string, itemID *string) error {
			_, err := a.Notify.Notify(ctx, botID, title, body, itemID)
			return err
		},
		Calendar:    a.Apple.UserAppointments,
		CalendarFor: a.Apple.MayReadCalendar,
		Accounts:    func(ctx context.Context) ([]apple.Account, error) { return a.Calendars.ForBot(ctx, "") },
		OfAccount:   a.Apple.AccountAppointments,
		Approvals:   a.Approvals,
		Give: func(ctx context.Context, botID, text string) error {
			_, err := eng.SendUserMessage(ctx, botID, engine.MessageInput{Text: text, Prepared: true, Others: "What was said in a call"})
			return err
		},
	})
}
