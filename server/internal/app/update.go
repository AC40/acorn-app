package app

import (
	"context"
	"fmt"
	"os"
	"slices"

	"acorn/internal/api"
	"acorn/internal/domain"
	"acorn/internal/release"
	"acorn/internal/selfupdate"
	"acorn/internal/store"
)

// newUpdates lets the app update this server.
func (a *App) newUpdates() *selfupdate.Service {
	return selfupdate.New(selfupdate.Options{Store: a.Store, DataDir: a.Opts.DataDir, Version: api.Version, Log: a.Opts.Log,
		Source: release.From(os.Getenv("ACORN_RELEASE_URL"), os.Getenv("ACORN_RELEASE_KEY")),
		Way:    func() selfupdate.Way { return selfupdate.Find(api.Version) },
		Busy:   a.busy,
		Tell: func(ctx context.Context, title, body string) {
			if _, err := a.Notify.Notify(ctx, "", title, body, nil); err != nil {
				a.Opts.Log.Error("update: tell the user", "err", err)
			}
		}})
}

// busy names what a restart would interrupt.
func (a *App) busy(ctx context.Context) ([]string, error) {
	var out []string
	bots, err := a.Store.Bots(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range bots {
		st := a.Engine.StatusOf(b)
		if st.CurrentTurnID != nil || len(st.Beside) > 0 {
			out = append(out, b.Name)
		}
	}
	groups, err := a.Groups.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		if a.Engine.GroupStatusOf(g.ID).State != domain.StateIdle {
			out = append(out, g.Name)
		}
	}
	tasks, err := a.Store.Tasks(ctx, store.TaskFilter{States: []domain.TaskState{domain.TaskRunning}, Live: true, Limit: 100})
	if err != nil {
		return nil, err
	}
	if len(tasks) > 0 {
		out = append(out, count(len(tasks), "task"))
	}
	meetings, err := a.Store.Meetings(ctx, store.MeetingFilter{Phase: store.OpenMeetings})
	if err != nil {
		return nil, err
	}
	meetings = slices.DeleteFunc(meetings, func(m store.MeetingRecord) bool { return m.State == domain.MeetingScheduled })
	if len(meetings) > 0 {
		out = append(out, count(len(meetings), "meeting"))
	}
	if a.voice != nil && a.voice.InCall() {
		out = append(out, "a voice call")
	}
	if a.Backups.Busy() {
		out = append(out, "a backup")
	}
	return out, nil
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
