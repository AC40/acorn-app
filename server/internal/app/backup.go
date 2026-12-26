package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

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
	o := BackupOptions(a.Store, a.Bus, a.Opts.DataDir, a.Opts.Log)
	o.Notify = a.Notify
	o.Restart = func() {
		select {
		case a.restart <- struct{}{}:
		default:
		}
	}
	return backup.New(o)
}

// BackupOptions are enough to make and list backups. "acorn backup" does that
// beside the running server.
func BackupOptions(st *store.Store, bus events.Publisher, dataDir string, log *slog.Logger) backup.Options {
	return backup.Options{Store: st, Bus: bus, DataDir: dataDir, Version: api.Version, Log: log,
		ServerName: func(ctx context.Context) string {
			name, _ := st.Setting(ctx, api.SettingServerName)
			return name
		},
		WithAudio: func(ctx context.Context) bool {
			set, err := meetings.SettingsOf(ctx, st)
			if err != nil && ctx.Err() == nil {
				log.Error("backup: read the settings of meetings", "err", err)
			}
			return set.BackUpAudio
		}}
}

// ApplyRestore puts a prepared restore in place. Call it before anything
// opens the data folder; without a prepared restore it does nothing.
func ApplyRestore(ctx context.Context, dataDir string, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	return backup.Apply(ctx, backup.ApplyOptions{DataDir: dataDir, Version: api.Version, Now: domain.Now(), Log: log,
		Settle: func(ctx context.Context, st *store.Store) error {
			if err := routines.AfterBackup(ctx, st, time.Now().UTC()); err != nil {
				return err
			}
			if err := channels.AfterBackup(ctx, st); err != nil {
				return err
			}
			return engine.AfterBackup(ctx, st)
		}})
}
