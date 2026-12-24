package app

import (
	"context"
	"errors"
	"log/slog"

	"acorn/internal/api"
	"acorn/internal/backup"
	"acorn/internal/channels"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/meetings"
	"acorn/internal/routines"
	"acorn/internal/store"
)

// ErrRestart is what Run returns when a prepared restore waits: the caller
// closes the app and starts the server from the beginning.
var ErrRestart = errors.New("the server restarts to go back to a backup")

func (a *App) newBackups() *backup.Service {
	a.restart = make(chan struct{}, 1)
	return backup.New(backup.Options{Store: a.Store, Bus: a.Bus, Notify: a.Notify, DataDir: a.Opts.DataDir, Version: api.Version, Log: a.Opts.Log,
		ServerName: func(ctx context.Context) string {
			name, _ := a.Store.Setting(ctx, api.SettingServerName)
			return name
		},
		WithAudio: func(ctx context.Context) bool { return meetings.SettingsOf(ctx, a.Store).BackUpAudio },
		Restart: func() {
			select {
			case a.restart <- struct{}{}:
			default:
			}
		}})
}

// ApplyRestore puts a prepared restore in place. Call it before anything
// opens the data folder; without a prepared restore it does nothing.
func ApplyRestore(ctx context.Context, dataDir string, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	return backup.Apply(ctx, backup.ApplyOptions{DataDir: dataDir, Version: api.Version, Now: domain.Now(), Log: log,
		Settle: func(ctx context.Context, st *store.Store) error {
			if err := routines.New(st, events.NewBus(1), nil, log).AfterBackup(ctx); err != nil {
				return err
			}
			if err := channels.AfterBackup(ctx, st); err != nil {
				return err
			}
			return engine.AfterBackup(ctx, st)
		}})
}
