package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acorn/internal/auth"
	"acorn/internal/backup"
	"acorn/internal/domain"
)

func plainApp(t *testing.T, data string) *App {
	t.Helper()
	sealer, err := LoadMasterKey(data)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), Options{DataDir: data, Sealer: sealer})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func must[T any](v T, err error) func(t *testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func addDevice(t *testing.T, a *App, name string) (string, string) {
	t.Helper()
	tok, hash := auth.NewDeviceToken()
	d := domain.Device{ID: domain.NewID(), Name: name, Platform: "cli", CreatedAt: domain.Now(), LastSeenAt: domain.Now()}
	if err := a.Store.CreateDevice(context.Background(), d, hash); err != nil {
		t.Fatal(err)
	}
	return d.ID, tok
}

func call(t *testing.T, url, tok, method, path, body string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, url+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// TestRestoreRoundTrip goes the whole way: a server with data, a backup,
// changes, a restore over HTTP, the restart, and the checks after it.
func TestRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	data := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CreateMasterKey(data); err != nil {
		t.Fatal(err)
	}
	a := plainApp(t, data)
	bot := must(a.Bots.Create(ctx, domain.BotInput{Name: domain.Ptr("Ann"), Instructions: domain.Ptr("Be kind."),
		Brain: &domain.Brain{Kind: "acp", AgentID: "x"}}))(t)
	home := must(a.Files.EnsureHome(bot.Handle))(t)
	write := func(p, s string, mode os.FileMode) {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "work", "plan.md"), "the plan", 0o644)
	write(filepath.Join(home, "run.sh"), "#!/bin/sh\n", 0o755)
	write(filepath.Join(home, ".cache", "big"), "cache", 0o644)
	if err := os.Symlink("work/plan.md", filepath.Join(home, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateSecret(ctx, domain.Secret{ID: "s1", Name: "API_KEY", CreatedAt: domain.Now()}, "hunter2-value"); err != nil {
		t.Fatal(err)
	}
	text := "Hello from before"
	say := func(text, status string) domain.Item {
		it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindUserMessage, Author: domain.Author{Type: domain.AuthorUser},
			Status: status, Text: &text, Data: json.RawMessage(`{}`)}
		if err := a.Writer.Create(ctx, &it); err != nil {
			t.Fatal(err)
		}
		return it
	}
	kept := say(text, domain.ItemDone)
	queued := say("never sent", domain.ItemQueued)
	hourly := must(a.Routines.Create(ctx, domain.RoutineInput{BotID: bot.ID, Name: "Hourly", Prompt: "x", Enabled: true,
		Schedule: domain.Schedule{Type: "cron", Cron: "0 * * * *", Timezone: "UTC"}}, "user"))(t)
	soon := domain.Now().Add(1500 * time.Millisecond)
	once := must(a.Routines.Create(ctx, domain.RoutineInput{BotID: bot.ID, Name: "Once", Prompt: "x", Enabled: true,
		Schedule: domain.Schedule{Type: "once", At: &soon}}, "user"))(t)
	// The hourly one was due before the backup's end, as after a long time.
	ts := must(a.Store.RoutineTriggers(ctx, hourly.ID))(t)
	past := domain.Now().Add(-3 * time.Hour)
	ts[0].State.NextRunAt = &past
	if err := a.Store.UpdateTriggerState(ctx, ts[0].ID, false, ts[0].State, domain.Now()); err != nil {
		t.Fatal(err)
	}
	_, keepTok := addDevice(t, a, "kept")
	goneID, goneTok := addDevice(t, a, "revoked later")

	b := must(a.Backups.Make(ctx))(t)
	if b.Manifest.Totals.Bots != 1 || b.Manifest.Totals.Secrets != 1 || b.Manifest.Totals.Routines != 2 || !b.Manifest.HasKey {
		t.Fatalf("manifest: %+v", b.Manifest)
	}
	p := must(a.Backups.Path(b.ID))(t)
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(filepath.Dir(p)); fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %o", fi.Mode().Perm())
	}

	// What happens after the backup.
	say("after the backup", domain.ItemDone)
	if _, err := a.Bots.Update(ctx, bot.ID, domain.BotInput{Name: domain.Ptr("Changed")}); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(home, "work", "plan.md"), "changed", 0o644)
	write(filepath.Join(home, "new.md"), "new", 0o644)
	write(filepath.Join(data, "newfolder", "x"), "x", 0o644)
	if err := a.Store.DeleteDevice(ctx, goneID); err != nil {
		t.Fatal(err)
	}
	_, lateTok := addDevice(t, a, "added later")
	time.Sleep(time.Until(soon) + 50*time.Millisecond)

	ln := must(net.Listen("tcp", "127.0.0.1:0"))(t)
	url := "http://" + ln.Addr().String()
	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx, ln) }()
	for i := 0; ; i++ {
		if c, err := net.Dial("tcp", ln.Addr().String()); err == nil {
			c.Close()
			break
		}
		if i > 100 {
			t.Fatal("no server")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st, body := call(t, url, keepTok, "POST", "/api/backups/"+b.ID+"/restore", `{}`); st != 400 || !bytes.Contains(body, []byte("not_confirmed")) {
		t.Fatalf("no confirmation: %d %s", st, body)
	}
	if st, body := call(t, url, keepTok, "POST", "/api/backups/"+b.ID+"/restore", `{"confirm":true}`); st != 202 {
		t.Fatalf("restore: %d %s", st, body)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrRestart) {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the server did not restart")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ApplyRestore(ctx, data, nil); err != nil {
		t.Fatal(err)
	}

	a = plainApp(t, data)
	defer a.Close()
	o := must(a.Backups.Overview(ctx))(t)
	if o.LastRestore == nil || !o.LastRestore.OK || o.LastRestore.SafetyID == "" {
		t.Fatalf("outcome: %+v", o.LastRestore)
	}
	// Apps drop what they keep when hello names another restore.
	if a.Hub.RestoreID == "" {
		t.Fatal("hello does not name the restore")
	}
	got := must(a.Store.Bot(ctx, bot.ID))(t)
	if got.Name != "Ann" || got.Instructions != "Be kind." {
		t.Fatalf("bot: %+v", got)
	}
	items, _, err := a.Store.ListItems(ctx, bot.ThreadID, 0, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, it := range items {
		seen[it.ID] = it.Status
		if domain.Deref(it.Text) == "after the backup" {
			t.Fatal("a message from after the backup is there")
		}
	}
	if seen[kept.ID] != domain.ItemDone || seen[queued.ID] != "cancelled" {
		t.Fatalf("items: %v", seen)
	}
	if v := must(a.Store.SecretValue(ctx, "API_KEY", domain.Now()))(t); v != "hunter2-value" {
		t.Fatal("the secret does not open")
	}
	if b, _ := os.ReadFile(filepath.Join(home, "link.md")); string(b) != "the plan" {
		t.Fatalf("file: %q", b)
	}
	if fi, err := os.Stat(filepath.Join(home, "run.sh")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatal("run.sh lost its mode")
	}
	for _, gone := range []string{filepath.Join(home, "new.md"), filepath.Join(data, "newfolder"), filepath.Join(home, ".cache", "big")} {
		if _, err := os.Lstat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there", gone)
		}
	}
	for tok, want := range map[string]bool{keepTok: true, lateTok: true, goneTok: false} {
		_, err := a.Store.DeviceByTokenHash(ctx, auth.HashToken(tok))
		if (err == nil) != want {
			t.Errorf("device signed in: %v, want %v", err == nil, want)
		}
	}
	h := must(a.Store.Routine(ctx, hourly.ID))(t)
	if !h.Enabled || h.NextRunAt == nil || !h.NextRunAt.After(domain.Now()) {
		t.Errorf("hourly: enabled %v, next %v", h.Enabled, h.NextRunAt)
	}
	if r := must(a.Store.Routine(ctx, once.ID))(t); r.Enabled || r.NextRunAt != nil {
		t.Errorf("the one-time run would start late: %v %v", r.Enabled, r.NextRunAt)
	}
	des, _ := os.ReadDir(data)
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".restore") {
			t.Errorf("left behind: %s", de.Name())
		}
	}

	// The safety copy brings the changes back.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	sp := filepath.Join(data, backup.Folder, o.LastRestore.SafetyID+backup.FileExt)
	if err := backup.Prepare(ctx, backup.PrepareOptions{DataDir: data, File: sp, ID: o.LastRestore.SafetyID, Now: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyRestore(ctx, data, nil); err != nil {
		t.Fatal(err)
	}
	a = plainApp(t, data)
	defer a.Close()
	if got := must(a.Store.Bot(ctx, bot.ID))(t); got.Name != "Changed" {
		t.Fatalf("the safety copy did not come back: %s", got.Name)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "new.md")); string(b) != "new" {
		t.Fatal("the new file did not come back")
	}
}

// TestRestoreOtherServer moves a backup to an empty data folder elsewhere.
func TestRestoreOtherServer(t *testing.T) {
	ctx := context.Background()
	from, to := t.TempDir(), t.TempDir()
	if err := CreateMasterKey(from); err != nil {
		t.Fatal(err)
	}
	a := plainApp(t, from)
	if err := a.Store.CreateSecret(ctx, domain.Secret{ID: "s1", Name: "K", CreatedAt: domain.Now()}, "value-1"); err != nil {
		t.Fatal(err)
	}
	up := domain.Upload{ID: "u1", Name: "a.txt", MimeType: "text/plain", Size: 1, Path: filepath.Join(from, "uploads", "u1", "a.txt"), CreatedAt: domain.Now()}
	_ = os.MkdirAll(filepath.Dir(up.Path), 0o700)
	_ = os.WriteFile(up.Path, []byte("a"), 0o600)
	if err := a.Store.CreateUpload(ctx, up); err != nil {
		t.Fatal(err)
	}
	b := must(a.Backups.Make(ctx))(t)
	var sent bytes.Buffer
	if err := a.Backups.Send(&sent, b.ID, "a long password"); err != nil {
		t.Fatal(err)
	}
	a.Close()

	if err := CreateMasterKey(to); err != nil { // another key
		t.Fatal(err)
	}
	a = plainApp(t, to)
	got := must(a.Backups.Upload(ctx, &sent))(t)
	if !got.Locked {
		t.Fatal("not locked")
	}
	if err := a.Backups.Restore(ctx, got.ID, ""); err == nil {
		t.Fatal("a locked backup was restored")
	}
	var p *backup.Problem
	if _, err := a.Backups.Unlock(ctx, got.ID, "not the password"); !errors.As(err, &p) || p.Code != "wrong_password" {
		t.Fatalf("wrong password: %v", err)
	}
	got = must(a.Backups.Unlock(ctx, got.ID, "a long password"))(t)
	if got.Locked || got.Manifest == nil {
		t.Fatalf("unlocked: %+v", got)
	}
	file := must(a.Backups.Path(got.ID))(t)
	a.Close()
	if err := backup.Prepare(ctx, backup.PrepareOptions{DataDir: to, File: file, ID: got.ID, Now: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyRestore(ctx, to, nil); err != nil {
		t.Fatal(err)
	}
	a = plainApp(t, to)
	defer a.Close()
	if v := must(a.Store.SecretValue(ctx, "K", domain.Now()))(t); v != "value-1" {
		t.Fatal("the secret does not open")
	}
	u := must(a.Store.Upload(ctx, "u1"))(t)
	if b, err := os.ReadFile(u.Path); err != nil || string(b) != "a" || !strings.HasPrefix(u.Path, to) {
		t.Fatalf("upload: %s %v", u.Path, err)
	}
}

// TestRestoreWithoutRoom changes nothing when the disk is full.
func TestRestoreWithoutRoom(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	if err := CreateMasterKey(data); err != nil {
		t.Fatal(err)
	}
	a := plainApp(t, data)
	defer a.Close()
	b := must(a.Backups.Make(ctx))(t)
	p := must(a.Backups.Path(b.ID))(t)
	full := func(string) (backup.Disk, error) {
		return backup.Disk{Total: 100 << 30, Free: 1 << 20, WarnBelow: 5 << 30, Level: backup.DiskCritical}, nil
	}
	err := backup.Prepare(ctx, backup.PrepareOptions{DataDir: data, File: p, ID: b.ID, Now: domain.Now(), Disk: full})
	var pr *backup.Problem
	if !errors.As(err, &pr) || pr.Code != "disk_low" {
		t.Fatalf("got %v", err)
	}
	if err := ApplyRestore(ctx, data, nil); err != nil {
		t.Fatal(err)
	}
}
