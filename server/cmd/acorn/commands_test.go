package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"acorn/internal/api"
	"acorn/internal/app"
	"acorn/internal/backup"
	"acorn/internal/doctor"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// output is what a command prints.
func output(t *testing.T, run func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	text := make(chan string)
	go func() { b, _ := io.ReadAll(r); text <- string(b) }()
	err = run()
	os.Stdout = old
	w.Close()
	return <-text, err
}

func clearEnv(t *testing.T) {
	for _, k := range []string{"ACORN_DATA", "ACORN_ADDR", "ACORN_PUBLIC_URL", "ACORN_DOMAIN", "ACORN_MASTER_KEY"} {
		t.Setenv(k, "")
	}
}

// addr is an address where nothing listens.
func addr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// server is a data folder that "acorn setup" made.
func server(t *testing.T) string {
	t.Helper()
	clearEnv(t)
	dir := filepath.Join(t.TempDir(), "data")
	if out, err := output(t, func() error {
		return cmdSetup([]string{"--data", dir, "--addr", addr(t), "--url", "http://box:7777", "--name", "Box", "--no-pair-code"})
	}); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return dir
}

func withStore(t *testing.T, dir string, fn func(ctx context.Context, st *store.Store)) {
	t.Helper()
	sealer, err := app.LoadMasterKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), app.DBPath(dir), sealer)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fn(context.Background(), st)
}

func setName(t *testing.T, dir, name string) {
	withStore(t, dir, func(ctx context.Context, st *store.Store) {
		if err := st.SetSetting(ctx, api.SettingServerName, name); err != nil {
			t.Fatal(err)
		}
	})
}

func nameOf(t *testing.T, dir string) (name string) {
	withStore(t, dir, func(ctx context.Context, st *store.Store) { name, _ = st.Setting(ctx, api.SettingServerName) })
	return name
}

func TestPairPrintsACodeThatWorksOnce(t *testing.T) {
	dir := server(t)
	use := func(code string) error {
		var err error
		withStore(t, dir, func(ctx context.Context, st *store.Store) { _, err = st.UsePairingCode(ctx, code, domain.Now()) })
		return err
	}
	out, err := output(t, func() error { return cmdPair([]string{"--data", dir, "--code-only"}) })
	code := strings.TrimSpace(out)
	if err != nil || !regexp.MustCompile(`^\d{6}$`).MatchString(code) {
		t.Fatalf("code %q %v", out, err)
	}
	if err := use(code); err != nil {
		t.Errorf("the code does not work: %v", err)
	}
	if use(code) == nil {
		t.Error("the code works twice")
	}

	out, err = output(t, func() error { return cmdPair([]string{"--data", dir, "--link", "72h"}) })
	link, code, ok := strings.Cut(strings.TrimSpace(out), "#")
	if err != nil || !ok || link != "http://box:7777/connect" || len(code) < 20 {
		t.Fatalf("link %q %v", out, err)
	}
	if err := use(code); err != nil {
		t.Errorf("the link does not work: %v", err)
	}

	out, err = output(t, func() error { return cmdPair([]string{"--data", dir}) })
	m := regexp.MustCompile(`Code\s+(\d{3}) (\d{3})`).FindStringSubmatch(out)
	if err != nil || m == nil || !strings.Contains(out, "http://box:7777") {
		t.Fatalf("for people: %v\n%s", err, out)
	}
	if err := use(m[1] + m[2]); err != nil {
		t.Errorf("the code for people does not work: %v", err)
	}

	empty := t.TempDir()
	if _, err := output(t, func() error { return cmdPair([]string{"--data", empty}) }); err == nil || !strings.Contains(err.Error(), "acorn setup") {
		t.Errorf("without a server: %v", err)
	}
	if des, _ := os.ReadDir(empty); len(des) != 0 {
		t.Errorf("the refused command left %v", des)
	}
}

func TestSetupAgainKeepsTheKey(t *testing.T) {
	dir := server(t)
	key, err := os.ReadFile(filepath.Join(dir, app.MasterKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, app.MasterKeyFile)); fi.Mode().Perm() != 0o600 {
		t.Errorf("others can read the key: %v", fi.Mode())
	}
	if _, err := output(t, func() error { return cmdSetup([]string{"--data", dir, "--no-pair-code"}) }); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(filepath.Join(dir, app.MasterKeyFile))
	if string(again) != string(key) || nameOf(t, dir) != "Box" {
		t.Error("a second setup changed the key or the name")
	}
}

func TestBackupAndRestore(t *testing.T) {
	dir := server(t)
	if out, err := output(t, func() error { return cmdBackup([]string{"--data", dir}) }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := output(t, func() error { return cmdBackup([]string{"--data", dir, "--list"}) })
	if err != nil || len(strings.Fields(out)) == 0 {
		t.Fatalf("list %q %v", out, err)
	}
	id := strings.Fields(out)[0]
	setName(t, dir, "Changed")

	// No terminal, no answer: nothing is replaced.
	if _, err := output(t, func() error { return cmdRestore([]string{"--data", dir, id}) }); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a yes: %v", err)
	}
	if _, err := output(t, func() error { return cmdRestore([]string{"--data", dir, "--yes", "no-such-backup"}) }); err == nil {
		t.Error("restored a backup that does not exist")
	}
	if n := nameOf(t, dir); n != "Changed" {
		t.Fatalf("a refused restore changed the data: %q", n)
	}
	if out, err := output(t, func() error { return cmdRestore([]string{"--data", dir, "--yes", id}) }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if n := nameOf(t, dir); n != "Box" {
		t.Errorf("restored, but the name is %q", n)
	}
}

func TestLockedBackup(t *testing.T) {
	dir := server(t)
	pw, wrong, file := filepath.Join(t.TempDir(), "pw"), filepath.Join(t.TempDir(), "wrong"), filepath.Join(t.TempDir(), "locked"+backup.FileExt)
	for f, text := range map[string]string{pw: "correct horse battery\n", wrong: "guess guess guess\n"} {
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := output(t, func() error { return cmdBackup([]string{"--data", dir, "--locked-to", file}) }); err == nil {
		t.Error("a locked backup without a password")
	}
	if out, err := output(t, func() error { return cmdBackup([]string{"--data", dir, "--locked-to", file, "--password-file", pw}) }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if des, _ := os.ReadDir(filepath.Join(dir, backup.Folder)); len(des) != 0 {
		t.Errorf("an open copy stays: %v", des)
	}
	if key, _ := os.ReadFile(filepath.Join(dir, app.MasterKeyFile)); len(key) == 0 {
		t.Fatal("no key")
	} else if raw, _ := os.ReadFile(file); strings.Contains(string(raw), strings.TrimSpace(string(key))) {
		t.Error("the key can be read in the locked file")
	}
	setName(t, dir, "Changed")
	for what, args := range map[string][]string{"no password": {}, "a wrong password": {"--password-file", wrong}} {
		if _, err := output(t, func() error { return cmdRestore(append([]string{"--data", dir, "--yes"}, append(args, file)...)) }); err == nil {
			t.Errorf("%s: restored", what)
		}
	}
	if n := nameOf(t, dir); n != "Changed" {
		t.Errorf("a wrong password changed the data: %q", n)
	}
	if out, err := output(t, func() error { return cmdRestore([]string{"--data", dir, "--yes", "--password-file", pw, file}) }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if n := nameOf(t, dir); n != "Box" {
		t.Errorf("restored, but the name is %q", n)
	}
	// Nothing that was unlocked stays behind.
	if left, _ := filepath.Glob(filepath.Join(dir, ".unlock-*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestPasswordFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "pw")
	write := func(text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(f, mode); err != nil {
			t.Fatal(err)
		}
	}
	write(" with spaces \r\n", 0o600)
	if p, err := passwordFrom(f); err != nil || p != " with spaces " {
		t.Errorf("got %q %v", p, err)
	}
	write("secret", 0o644)
	if p, err := passwordFrom(f); err == nil || p != "" || strings.Contains(err.Error(), "secret") {
		t.Errorf("others can read it: %q %v", p, err)
	}
	write("\n", 0o600)
	if _, err := passwordFrom(f); err == nil {
		t.Error("took an empty password")
	}
	if _, err := passwordFrom(f + "x"); err == nil {
		t.Error("took a file that is not there")
	}
}

func TestDoctor(t *testing.T) {
	dir := server(t)
	look := func(id, dir string, state doctor.State) {
		t.Helper()
		if ch := machineCheck(t, id, dir, ""); ch.State != state || (state != doctor.OK && ch.Hint == "") {
			t.Errorf("%+v, want %s", ch, state)
		}
	}
	look("data", dir, doctor.OK)
	look("key", dir, doctor.OK)
	look("database", dir, doctor.OK)

	look("data", filepath.Join(dir, "missing"), doctor.Fail)
	look("key", t.TempDir(), doctor.Fail)
	look("database", t.TempDir(), doctor.Warn) // comes with the first start
	if ch := doctor.Tool("no-such-program-of-acorn", "Why.", "Install it.").Run(t.Context()); ch.State != doctor.Warn || ch.Hint == "" {
		t.Errorf("%+v", ch)
	}

	key := filepath.Join(dir, app.MasterKeyFile)
	if err := os.WriteFile(key, []byte("cut off"), 0o600); err != nil {
		t.Fatal(err)
	}
	look("key", dir, doctor.Fail)
	if err := os.WriteFile(app.DBPath(dir), []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	look("database", dir, doctor.Fail)
	if out, err := output(t, func() error { return cmdDoctor([]string{"--data", dir}) }); err == nil || !strings.Contains(out, "✗ Database") {
		t.Errorf("the whole doctor: %v\n%s", err, out)
	}
}

// machineCheck runs one check of "acorn doctor".
func machineCheck(t *testing.T, id, dir, addr string) doctor.Check {
	t.Helper()
	for _, p := range app.MachineChecks(dir, addr) {
		if p.ID == id {
			return p.Run(t.Context())
		}
	}
	t.Fatalf("there is no check %q", id)
	return doctor.Check{}
}

func TestDoctorKnowsWhoHasThePort(t *testing.T) {
	dir, good := t.TempDir(), addr(t)
	if ch := machineCheck(t, "port", dir, good); ch.State != doctor.OK || !strings.Contains(ch.Message, "free") {
		t.Errorf("a free port: %+v", ch)
	}
	answer := `{"name":"Box","version":"1.2.3"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, answer) }))
	defer srv.Close()
	taken := strings.TrimPrefix(srv.URL, "http://")
	if ch := machineCheck(t, "port", dir, taken); ch.State != doctor.OK || !strings.Contains(ch.Message, "Acorn 1.2.3 (Box)") {
		t.Errorf("Acorn itself: %+v", ch)
	}
	answer = `<html>`
	if ch := machineCheck(t, "port", dir, taken); ch.State == doctor.OK || ch.Hint == "" {
		t.Errorf("another program: %+v", ch)
	}
}
