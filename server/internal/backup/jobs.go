package backup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"acorn/internal/usertz"
)

type JobKind string

const (
	JobBackup  JobKind = "backup"
	JobAuto    JobKind = "auto"
	JobRestore JobKind = "restore"
	JobUpload  JobKind = "upload"
	JobCopy    JobKind = "copy"
	JobFetch   JobKind = "fetch"
)

type Job struct {
	Kind      JobKind   `json:"kind"`
	Step      string    `json:"step"`
	Progress  float64   `json:"progress"`
	StartedAt time.Time `json:"startedAt"`
	CanCancel bool      `json:"canCancel"`
}

var errCancelled = fmt.Errorf("the user cancelled it: %w", context.Canceled)

func (s *Service) begin(parent context.Context, kind JobKind, step string) (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil {
		return nil, ErrBusy
	}
	ctx, cancel := context.WithCancelCause(parent)
	s.job, s.cancel = &Job{Kind: kind, Step: step, StartedAt: s.Now(), CanCancel: true}, cancel
	return ctx, nil
}

func (s *Service) end() {
	s.mu.Lock()
	s.cancel(nil)
	s.job, s.cancel = nil, nil
	s.mu.Unlock()
	s.changed()
}

func (s *Service) step(text string, progress float64) {
	s.mu.Lock()
	if s.job == nil {
		s.mu.Unlock()
		return
	}
	fresh := s.job.Step != text
	s.job.Step, s.job.Progress = text, min(1, max(0, progress))
	now := time.Now()
	tell := fresh || now.Sub(s.told) > 400*time.Millisecond
	if tell {
		s.told = now
	}
	s.mu.Unlock()
	if tell {
		s.changed()
	}
}

func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil
}

func (s *Service) Cancel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil || !s.job.CanCancel {
		return false
	}
	s.cancel(errCancelled)
	return true
}

func (s *Service) finish(ctx context.Context, o Outcome, keys ...string) {
	values := map[string]string{lastKey: toJSON(o)}
	for _, k := range keys {
		values[k] = toJSON(o)
	}
	if err := s.Store.SetSettings(context.WithoutCancel(ctx), values); err != nil {
		s.Log.Error("backup: store the result", "err", err)
	}
}

func (s *Service) LastBackup(ctx context.Context) (*Outcome, error) {
	return s.outcome(ctx, lastBackupKey)
}

func (s *Service) outcome(ctx context.Context, key string) (*Outcome, error) {
	var o *Outcome
	v, err := s.Store.Setting(ctx, key)
	if err := readJSON(v, err, &o); err != nil {
		return nil, fmt.Errorf("read how the last job ended: %w", err)
	}
	return o, nil
}

func (s *Service) beginBackup(parent context.Context) (context.Context, error) {
	return s.begin(parent, JobBackup, "Copying the database")
}

func (s *Service) Start(ctx context.Context) error {
	if _, err := s.roomFor(ctx); err != nil {
		return err
	}
	jctx, err := s.beginBackup(s.life)
	if err != nil {
		return err
	}
	s.changed()
	s.running.Go(func() {
		defer s.end()
		_, _ = s.record(jctx, KindManual)
	})
	return nil
}

func (s *Service) Make(ctx context.Context) (Backup, error) {
	if _, err := s.roomFor(ctx); err != nil {
		return Backup{}, err
	}
	jctx, err := s.beginBackup(ctx)
	if err != nil {
		return Backup{}, err
	}
	defer s.end()
	return s.record(jctx, KindManual)
}

func (s *Service) record(ctx context.Context, kind Kind) (Backup, error) {
	b, skipped, err := s.make(ctx, kind)
	o := Outcome{Kind: JobBackup, At: s.Now(), OK: err == nil, BackupID: b.ID, Skipped: skipped[:min(50, len(skipped))]}
	if kind == KindAuto {
		o.Kind = JobAuto
	}
	switch {
	case errors.Is(err, context.Canceled):
		o.Message = "The backup was cancelled."
	case err != nil:
		o.Message = sentence(err)
		s.Log.Error("backup: failed", "kind", kind, "err", err)
	default:
		switch n := len(skipped); n {
		case 0:
			o.Message = "Everything is in the backup."
		case 1:
			o.Message = "One file could not be read and is not in the backup."
		default:
			o.Message = fmt.Sprintf("%d files could not be read and are not in the backup.", n)
		}
		s.Log.Info("backup: made", "id", b.ID, "kind", kind, "bytes", b.Size)
	}
	if errors.Is(err, context.Canceled) {
		s.finish(ctx, o)
	} else {
		s.finish(ctx, o, lastBackupKey)
	}
	return b, err
}

func (s *Service) make(ctx context.Context, kind Kind) (Backup, []string, error) {
	c, err := s.Settings(ctx)
	if err != nil {
		return Backup{}, nil, err
	}
	fixed, err := s.fixed()
	if err != nil {
		return Backup{}, nil, err
	}
	name := ""
	if s.ServerName != nil {
		name = s.ServerName(ctx)
	}
	b, skipped, err := write(ctx, writeOptions{noAudio: s.WithAudio != nil && !s.WithAudio(ctx), dataDir: s.DataDir, kind: kind, version: s.Version, serverName: name,
		now: s.Now(), limit: c.MaxBytes, left: max(c.MaxBytes-fixed, 0), disk: s.Disk, step: s.step})
	if err == nil {
		s.prune(c, b.ID)
	}
	return b, skipped, err
}

func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	level := ""
	for i := 0; ; i++ {
		if i%60 == 0 {
			sweepTemp(s.dir())
		}
		if i%5 == 0 {
			level = s.watchDisk(ctx, level)
		}
		if i > 0 {
			s.Tick(ctx)
			s.running.Go(func() { s.copyDue(ctx) })
		}
		select {
		case <-ctx.Done():
			s.stop()
			s.Cancel()
			s.running.Wait()
			return
		case <-t.C:
		}
	}
}

func (s *Service) Tick(ctx context.Context) {
	due, err := s.due(ctx)
	if err != nil {
		s.Log.Error("backup: read the schedule", "err", err)
	}
	if !due {
		return
	}
	jctx, err := s.beginBackup(ctx)
	if err != nil {
		return
	}
	defer s.end()
	if err := s.setAttempt(ctx, s.Now()); err != nil {
		s.Log.Error("backup: note the scheduled run", "err", err)
		return
	}
	b, err := s.record(jctx, KindAuto)
	if err == nil {
		s.wantCopy(ctx, b.ID)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		body := sentence(err)
		var p *Problem
		if errors.As(err, &p) {
			body += " " + p.Hint
		}
		s.note(ctx, "The automatic backup failed", body)
	}
}

func (s *Service) due(ctx context.Context) (bool, error) {
	c, err := s.Settings(ctx)
	if err != nil || c.Every == EveryOff {
		return false, err
	}
	last, err := s.attempt(ctx)
	return err == nil && last.Before(c.slot(s.Now(), usertz.Location(ctx, s.Store), true)), err
}

func (s *Service) note(ctx context.Context, title, body string) {
	if s.Notify != nil {
		if _, err := s.Notify.Notify(ctx, "", title, body, nil); err != nil {
			s.Log.Error("backup: tell the user", "err", err)
		}
	}
}
