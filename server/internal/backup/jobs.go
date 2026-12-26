package backup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"acorn/internal/usertz"
)

// JobKind is what a job does.
type JobKind string

const (
	JobBackup  JobKind = "backup"
	JobAuto    JobKind = "auto" // only of an Outcome: a backup of the schedule
	JobRestore JobKind = "restore"
	JobUpload  JobKind = "upload"
	JobCopy    JobKind = "copy"  // to another place
	JobFetch   JobKind = "fetch" // from there
)

// Job is what runs now.
type Job struct {
	Kind JobKind `json:"kind"`
	// Step is what happens now, in words.
	Step string `json:"step"`
	// Progress is 0 to 1; 0 while the amount is not known.
	Progress  float64   `json:"progress"`
	StartedAt time.Time `json:"startedAt"`
	// CanCancel is false once the server changes over.
	CanCancel bool `json:"canCancel"`
}

// errCancelled is the cause of a job that the user cancelled. One that ends
// with the server has another cause.
var errCancelled = fmt.Errorf("the user cancelled it: %w", context.Canceled)

// begin claims the one job slot. The job ends with parent, or when the user
// cancels it.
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

// Busy says whether a job runs.
func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != nil
}

// Cancel stops the running job. Nothing half-made stays.
func (s *Service) Cancel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil || !s.job.CanCancel {
		return false
	}
	s.cancel(errCancelled)
	return true
}

// finish keeps how a job ended, also when the job was cancelled.
func (s *Service) finish(ctx context.Context, o Outcome, keys ...string) {
	values := map[string]string{lastKey: toJSON(o)}
	for _, k := range keys {
		values[k] = toJSON(o)
	}
	if err := s.Store.SetSettings(context.WithoutCancel(ctx), values); err != nil {
		s.Log.Error("backup: store the result", "err", err)
	}
}

// LastBackup is how the last backup ended that nobody cancelled (nil: none).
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

// beginBackup claims the slot for a backup that parent owns.
func (s *Service) beginBackup(parent context.Context) (context.Context, error) {
	return s.begin(parent, JobBackup, "Copying the database")
}

// Start makes a backup in the background.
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
		_, _ = s.record(jctx, KindManual) // the page shows how it went
	})
	return nil
}

// Make makes a backup now and waits for it.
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

// record makes a backup and stores how it went.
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

// make writes one backup into the backup folder.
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

// Run makes the scheduled backups and watches the disk until ctx ends. Then
// it cancels the running job, and waits for what runs beside a request.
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
		if i > 0 { // not in the first minute: the server is busy starting
			s.Tick(ctx)
			s.running.Go(func() { s.copyDue(ctx) }) // can take hours; the job keeps it alone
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

// Tick makes a backup when one is due. A time the server slept through is
// made up for once.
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
		return // busy: the next minute tries again
	}
	defer s.end()
	// Without this note the next minute would make a backup again.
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

// due says whether the schedule has a time that no run has answered.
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
