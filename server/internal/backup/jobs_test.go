package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func empty(t *testing.T, dir string) {
	t.Helper()
	if des, _ := os.ReadDir(dir); len(des) != 0 {
		t.Errorf("left behind: %v", des)
	}
}

func TestCancelledBackupLeavesNothing(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.Make(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled before the start: %v", err)
	}
	empty(t, e.dir())

	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	step := func(text string, _ float64) {
		if text == "Saving files" {
			cancel()
		}
	}
	if _, _, err := write(ctx, writeOptions{dataDir: e.data, kind: KindManual, now: e.now, disk: e.Disk, step: step}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled while files are saved: %v", err)
	}
	empty(t, e.dir())
}

// slowFile is an upload that goes on for as long as somebody reads it.
type slowFile struct {
	started chan struct{}
	reads   int
}

func (f *slowFile) Read(p []byte) (int, error) {
	if f.reads++; f.reads == 1 {
		close(f.started)
	}
	if f.reads > 2000 {
		return 0, io.EOF
	}
	time.Sleep(time.Millisecond)
	return 1, nil
}

func TestCancelStopsAnUpload(t *testing.T) {
	t.Parallel()
	e := setup(t)
	f := &slowFile{started: make(chan struct{})}
	got := make(chan error, 1)
	go func() { _, err := e.Upload(context.Background(), f); got <- err }()
	<-f.started
	if o, err := e.Overview(context.Background()); err != nil || o.Job == nil || o.Job.Kind != "upload" || !o.Job.CanCancel {
		t.Errorf("the page shows %+v, %v", o.Job, err)
	}
	if !e.Cancel() {
		t.Fatal("cannot cancel")
	}
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Fatalf("the upload went on: %v", err)
	}
	empty(t, e.dir())
}

// Old backups go by the choices of the user, never by the defaults.
func TestUnreadableSettingsRemoveNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := setup(t)
	b, err := e.Make(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.Path(b.ID)
	raw, _ := os.ReadFile(p)
	for i := range DefaultSettings().Keep + 3 {
		if err := os.WriteFile(filepath.Join(e.dir(), fmt.Sprintf("2026010%d-000000-auto%s", i, FileExt)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := kinds(t, e.Service)
	if err := e.Store.SetSetting(ctx, settingsKey, "{"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Make(ctx); err == nil {
		t.Error("a backup was made without the settings")
	}
	if after := kinds(t, e.Service); after != before {
		t.Errorf("before %s, after %s", before, after)
	}
}

// A schedule that cannot note its last run would make a backup every minute.
func TestScheduleWaitsWhenItCannotNoteTheRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := setup(t)
	c := DefaultSettings()
	c.Every = EveryDay
	if err := e.SetSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.DB().Exec(`CREATE TRIGGER full BEFORE UPDATE ON settings WHEN new.key = '` + attemptKey + `' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(24 * time.Hour)
	e.Tick(ctx)
	if k := kinds(t, e.Service); k != "" {
		t.Fatalf("made: %s", k)
	}
}

// The database closes after Run: nothing may write to it then.
func TestRunLeavesNoJobBehind(t *testing.T) {
	t.Parallel()
	e := setup(t)
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.Run(ctx)
	o, err := e.Overview(context.Background())
	if err != nil || o.Job != nil || o.Last == nil {
		t.Fatalf("job %+v, last %+v, %v", o.Job, o.Last, err)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.running.Wait()
	if o, _ = e.Overview(context.Background()); o.Last.OK {
		t.Error("a backup was made after the end")
	}
}
