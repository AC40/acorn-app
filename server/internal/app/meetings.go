package app

import (
	"context"
	"net"
	"slices"
	"strconv"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/apple"
	"acorn/internal/engine"
	"acorn/internal/meetings"
	"acorn/internal/tools"
	"acorn/internal/voice"
)

// newMeetings makes the meetings feature. The parts that come later (engine,
// tools) are put in by connectMeetings.
func (a *App) newMeetings() *meetings.Service {
	port := 7777
	if _, p, err := net.SplitHostPort(a.Opts.Addr); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			port = n
		}
	}
	return meetings.New(meetings.Deps{Store: a.Store, Bus: a.Bus, Writer: a.Writer, Speech: voice.NewScribe(a.Store), DataDir: a.Opts.DataDir, Port: port, Log: a.Opts.Log,
		Notify: func(ctx context.Context, botID, title, body string, itemID *string) error {
			_, err := a.Notify.Notify(ctx, botID, title, body, itemID)
			return err
		},
		Calendar: func(ctx context.Context, until time.Time) (string, string, []appevents.Appointment, error) {
			return a.Apple.UserAppointments(ctx, until)
		},
		CalendarFor: func(ctx context.Context, botID string) bool {
			return slices.Contains(a.Apple.Grants(ctx, botID), apple.Calendar)
		},
		Approvals: a.Approvals,
	})
}

func (a *App) connectMeetings() {
	m := a.Meetings
	m.Ask, m.Tell, m.Turn = a.Engine.AskBare, a.Engine.TellLater, a.Tools.TurnOf
	m.Readers = a.Engine.Readers
	m.Give = func(ctx context.Context, botID, text string) error {
		_, err := a.Engine.SendUserMessage(ctx, botID, engine.MessageInput{Text: text, Prepared: true, Others: "What was said in a call"})
		return err
	}
	m.UserSaid = func(ctx context.Context, call tools.Call) []string {
		return a.Engine.TurnInfo(ctx, call.BotID, a.Tools.TurnOf(ctx, call), "").UserSaid
	}
}
