package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"acorn/internal/backup"
	"acorn/internal/diag"
	"acorn/internal/doctor"
	"acorn/internal/domain"
	"acorn/internal/store"
)

func opsApp(t *testing.T) *App {
	t.Helper()
	logs, log := diag.NewLogs(&bytes.Buffer{}, slog.LevelInfo)
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Log: log, Logs: logs,
		Full: true, RegistryURL: "-", AgentHome: t.TempDir(), SandboxMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func (a *App) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := a.Store.DB().Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestDiagnosticsKnowNamesInTheTrash(t *testing.T) {
	t.Parallel()
	a := opsApp(t)
	b, err := a.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Hildegard"), Brain: &domain.Brain{Kind: "acp", AgentID: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Bots.Delete(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	a.Opts.Log.Warn("x", "err", "Hildegard does not answer")
	text, err := a.diagnostics(t.Context())
	if err != nil || strings.Contains(text, "Hildegard") || !strings.Contains(text, "[name] does not answer") {
		t.Fatalf("%v\n%s", err, text)
	}
}

// A text that may still hold a secret must not go out.
func TestNoDiagnosticsWithoutTheSecrets(t *testing.T) {
	t.Parallel()
	a := opsApp(t)
	if err := a.Store.CreateSecret(t.Context(), domain.Secret{ID: "s1", Name: "K", CreatedAt: domain.Now()}, "hunter2-value"); err != nil {
		t.Fatal(err)
	}
	a.Opts.Log.Warn("x", "err", "the key hunter2-value is wrong")
	text, err := a.diagnostics(t.Context())
	if err != nil || strings.Contains(text, "hunter2") || !strings.Contains(text, "the key [secret] is wrong") {
		t.Fatalf("%v\n%s", err, text)
	}
	a.exec(t, `UPDATE secrets SET sealed = x'00'`)
	if text, err := a.diagnostics(t.Context()); err == nil {
		t.Fatalf("a text went out:\n%s", text)
	}
}

func TestBackupCheck(t *testing.T) {
	t.Parallel()
	a, ctx := opsApp(t), t.Context()
	look := func(want doctor.State, says string) {
		t.Helper()
		if c := a.backupCheck(ctx); c.State != want || !strings.Contains(c.Message, says) || c.State != doctor.OK && c.Page != doctor.PageBackups {
			t.Fatalf("%+v, want %s: %s", c, want, says)
		}
	}
	look(doctor.Warn, "off")
	c, err := a.Backups.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Every = backup.EveryDay
	if err := a.Backups.SetSettings(ctx, c); err != nil {
		t.Fatal(err)
	}
	look(doctor.OK, "still to come")
	room := a.Backups.Disk
	a.Backups.Disk = func(dir string) (backup.Disk, error) { a.Backups.Cancel(); return room(dir) } // while the backup is made
	if _, err := a.Backups.Make(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled backup: %v", err)
	}
	a.Backups.Disk = room
	look(doctor.OK, "still to come")
	a.Backups.DataDir += "/gone"
	if _, err := a.Backups.Make(ctx); err == nil {
		t.Fatal("a backup of nothing was made")
	}
	a.Backups.DataDir = a.Opts.DataDir
	look(doctor.Fail, "did not work")
	if _, err := a.Backups.Make(ctx); err != nil {
		t.Fatal(err)
	}
	look(doctor.OK, "the newest is of")
}

func TestCopyCheck(t *testing.T) {
	t.Parallel()
	a := opsApp(t)
	if c := a.copyCheck(t.Context()); c.State != doctor.Warn || c.Page != doctor.PageCopies {
		t.Fatalf("off: %+v", c)
	}
	if err := a.Backups.SetOffsite(t.Context(), backup.OffsitePatch{On: domain.Ptr(true), Host: domain.Ptr("127.0.0.1"), Port: domain.Ptr(1), User: domain.Ptr("me"),
		Login: domain.Ptr("x"), Password: domain.Ptr("a long password")}); err != nil {
		t.Fatal(err)
	}
	if c := a.copyCheck(t.Context()); c.State != doctor.OK || !strings.Contains(c.Message, "still to come") {
		t.Fatalf("on: %+v", c)
	}
	a.exec(t, `UPDATE settings SET value = '{' WHERE key = 'backup:offsite_state'`)
	if c := a.copyCheck(t.Context()); c.State != doctor.Warn {
		t.Fatalf("unreadable: %+v", c)
	}
}

func TestBusyNamesWhatRuns(t *testing.T) {
	t.Parallel()
	a := opsApp(t)
	for i, s := range []domain.MeetingState{domain.MeetingLive, domain.MeetingProcessing, domain.MeetingScheduled, domain.MeetingDone} {
		if err := a.Store.CreateMeeting(t.Context(), store.MeetingRecord{Meeting: domain.Meeting{ID: string(rune('a' + i)), State: s}}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := a.busy(t.Context()); err != nil || strings.Join(got, ", ") != "2 meetings" {
		t.Fatalf("%q %v", got, err)
	}
	a.exec(t, `DROP TABLE tasks`)
	if got, err := a.busy(t.Context()); err == nil {
		t.Fatalf("it says %q without a look at the tasks", got)
	}
}
