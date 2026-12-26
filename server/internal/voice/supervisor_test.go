//go:build linux || darwin

package voice

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/store"
)

var silent = slog.New(slog.DiscardHandler)

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func script(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+text), 0o700); err != nil {
		t.Fatal(err)
	}
}

// clearEnv takes the variables of the machine away.
func clearEnv(t *testing.T) {
	for _, k := range []string{"ACORN_VOICE_PORT", "ACORN_LIVEKIT_URL", "ACORN_LIVEKIT_CLIENT_URL", "ACORN_LIVEKIT_KEY", "ACORN_LIVEKIT_SECRET", "ACORN_LIVEKIT_BIN"} {
		t.Setenv(k, "")
	}
	t.Setenv("ACORN_VOICE_NODE_IP", "192.0.2.7")
}

// wanting is the store of a server whose user wants calls: it has a key.
func wanting(t *testing.T) *store.Store {
	t.Helper()
	st := emptyStore(t)
	putKey(t, st, true)
	return st
}

func pids(t *testing.T, file string) []int {
	t.Helper()
	raw, _ := os.ReadFile(file)
	var out []int
	for _, l := range strings.Fields(string(raw)) {
		n, err := strconv.Atoi(l)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// The worker crashes while Acorn runs: the apps see why, it starts again by
// itself, and nothing of it is left when the server stops.
func TestWorkerIsStartedAgainAfterACrash(t *testing.T) {
	clearEnv(t)
	data := t.TempDir()
	dir := filepath.Join(data, "voice")
	lk := filepath.Join(data, "livekit")
	script(t, lk, `exec sleep 600`)
	t.Setenv("ACORN_LIVEKIT_BIN", lk)
	s, conf, secret, err := NewSupervisor(SupervisorOptions{Store: wanting(t), DataDir: data, AcornURL: "http://127.0.0.1:1", Log: silent})
	if err != nil {
		t.Fatal(err)
	}
	// The packages are there already, so nothing is installed.
	stamp, err := s.writeAgent()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "venv.stamp"), []byte(stamp), 0o600); err != nil {
		t.Fatal(err)
	}
	started, env := filepath.Join(data, "pids"), filepath.Join(data, "env")
	script(t, s.venvPython(), `env > `+env+`
echo "no such module" >&2
sleep 600 &
echo $$ $! >> `+started+`
wait`)

	if st := s.Status(); st.State != "setting_up" {
		t.Errorf("before the start: %+v", st)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan struct{})
	go func() { s.Run(ctx); close(ended) }()
	until(t, "ready", func() bool { return s.Status().State == "ready" && len(pids(t, started)) == 2 })
	raw, _ := os.ReadFile(env)
	for _, want := range []string{"ACORN_VOICE_SECRET=" + secret, "LIVEKIT_API_SECRET=" + conf.APISecret, "LIVEKIT_URL=" + conf.URL} {
		if !strings.Contains(string(raw), want+"\n") {
			t.Errorf("the worker does not get %s", strings.SplitN(want, "=", 2)[0])
		}
	}

	first := pids(t, started)
	for _, p := range first {
		_ = syscall.Kill(p, syscall.SIGKILL)
	}
	until(t, "the apps see the crash", func() bool { return s.Status().State == "error" })
	if st := s.Status(); st.Hint == nil || !strings.Contains(*st.Hint, "no such module") {
		t.Errorf("the reason is missing: %+v", st)
	}
	until(t, "ready again", func() bool { return s.Status().State == "ready" && len(pids(t, started)) == 4 })

	cancel()
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the server cannot stop")
	}
	until(t, "all processes are gone", func() bool {
		for _, p := range pids(t, started)[2:] {
			if alive(p) {
				return false
			}
		}
		return true
	})
}

// A program that cannot start is tried again, less and less often.
func TestProcessThatCannotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		began := time.Now()
		var starts []time.Duration
		p := &process{name: "worker", log: silent, out: &logFile{path: filepath.Join(t.TempDir(), "worker.log"), log: silent}, cmd: func() *exec.Cmd {
			starts = append(starts, time.Since(began))
			return exec.CommandContext(ctx, filepath.Join(t.TempDir(), "missing"))
		}}
		go p.run(ctx)
		time.Sleep(8 * time.Second)
		synctest.Wait()
		if ok, e := p.state(); ok || e == "" {
			t.Errorf("running %v, error %q", ok, e)
		}
		cancel()
		synctest.Wait()
		if want := []time.Duration{0, time.Second, 3 * time.Second, 7 * time.Second}; !slices.Equal(starts, want) {
			t.Errorf("started at %v, want %v", starts, want)
		}
	})
}

func TestSetupThatFails(t *testing.T) {
	clearEnv(t)
	data := t.TempDir()
	// LiveKit elsewhere: only the worker is set up here.
	t.Setenv("ACORN_LIVEKIT_URL", "wss://calls.example.com")
	if _, _, _, err := NewSupervisor(SupervisorOptions{Store: wanting(t), DataDir: data}); err == nil {
		t.Error("took a LiveKit server without its key")
	}
	t.Setenv("ACORN_LIVEKIT_KEY", "k")
	t.Setenv("ACORN_LIVEKIT_SECRET", "s")
	s, conf, _, err := NewSupervisor(SupervisorOptions{Store: wanting(t), DataDir: data, Log: silent})
	if err != nil || conf.ClientURL != "wss://calls.example.com" || s.ownLK {
		t.Fatalf("%+v %v", conf, err)
	}
	// A Python without its packages, and an installer that fails.
	script(t, s.venvPython(), `exit 0`)
	bin := t.TempDir()
	script(t, filepath.Join(bin, "uv"), `echo "Downloading" >&2; echo "no space left on device" >&2; exit 1`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { s.Run(ctx); close(ended) }() // it tries again until the server stops
	defer func() { cancel(); <-ended }()
	until(t, "an error", func() bool { return s.Status().State == "error" })
	if st := s.Status(); st.State != "error" || st.Hint == nil || !strings.Contains(*st.Hint, "no space left on device") {
		t.Errorf("status %+v", st)
	}
	if _, err := os.Stat(filepath.Join(data, "voice", "venv.stamp")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a failed setup counts as done")
	}
}

// Without anybody who wants calls, nothing is downloaded or started.
func TestWaitsUntilCallsAreWanted(t *testing.T) {
	clearEnv(t)
	s, _, _, err := NewSupervisor(SupervisorOptions{Store: emptyStore(t), DataDir: t.TempDir(), Log: silent})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s.Run(ctx)
	if _, err := os.Stat(filepath.Join(s.dir, "agent")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the setup began")
	}
}

func TestKeysAndAddresses(t *testing.T) {
	clearEnv(t)
	data := t.TempDir()
	t.Setenv("ACORN_VOICE_PORT", "9100")
	s, conf, secret, err := NewSupervisor(SupervisorOptions{Store: wanting(t), DataDir: data, Log: silent})
	if err != nil {
		t.Fatal(err)
	}
	if conf.URL != "ws://127.0.0.1:9100" || conf.ClientPort != "9100" || conf.ClientURL != "" {
		t.Errorf("addresses %+v", conf)
	}
	path := filepath.Join(data, "voice", "livekit-keys.json")
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the file with the keys: %v %v", fi, err)
	}
	// The next start keeps the keys of LiveKit, and has a new secret for the worker.
	_, again, secret2, _ := NewSupervisor(SupervisorOptions{Store: wanting(t), DataDir: data, Domain: "acorn.example.com", Log: silent})
	if again.APIKey != conf.APIKey || again.APISecret != conf.APISecret || secret == secret2 || len(secret) < 32 {
		t.Error("keys after a restart")
	}
	if again.ClientURL != "wss://acorn.example.com" {
		t.Errorf("with a domain, apps join at %s", again.ClientURL)
	}
	// A file that was cut off is replaced.
	if err := os.WriteFile(path, []byte(`{"key":"x"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if k, err := s.keys(); err != nil || k.Key == "x" || len(k.Secret) < 32 {
		t.Errorf("keys %v", err)
	}
	t.Setenv("ACORN_VOICE_PORT", "99999")
	if _, conf, _, _ := NewSupervisor(SupervisorOptions{Store: wanting(t), DataDir: data, Log: silent}); conf.ClientPort != "7880" {
		t.Errorf("a port that cannot be: %s", conf.ClientPort)
	}
}

// Behind a domain, LiveKit's own port must not be open to the world.
func TestLiveKitListensAtHomeWithADomain(t *testing.T) {
	s := &Supervisor{lkPorts: lkPorts{7880, 7881, 7882}, nodeIP: "192.0.2.7", lk: LiveKit{APIKey: "k", APISecret: "s"}}
	if c := s.livekitConfig(); strings.Contains(c, "bind_addresses") || !strings.Contains(c, "node_ip: 192.0.2.7\n") || !strings.Contains(c, "  k: s\n") {
		t.Errorf("without a domain:\n%s", c)
	}
	s.domain = "acorn.example.com"
	if c := s.livekitConfig(); !strings.Contains(c, "bind_addresses: [127.0.0.1]\n") {
		t.Errorf("with a domain:\n%s", c)
	}
}

func TestLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.log")
	if got := lastLine("exit status 1", path); got != "exit status 1" {
		t.Errorf("without a log: %q", got)
	}
	if err := os.WriteFile(path, append(bytes.Repeat([]byte("old\n"), 2<<20), "the reason\n\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := lastLine("", path); !strings.HasSuffix(got, ": the reason") {
		t.Errorf("last line %q", got)
	}
	w := &logFile{path: path, log: silent}
	defer w.Close()
	_, _ = w.Write([]byte("new\n"))
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "new\n" {
		t.Errorf("a log of 8 MB is not cut: %d bytes, %v", len(raw), err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Errorf("the old part is gone: %v", err)
	}
}

// A setup that fails once (no internet) is tried again without a restart.
func TestSetupTriesAgain(t *testing.T) {
	bin, data := t.TempDir(), t.TempDir()
	// The first run fails. Later ones make a "Python" that just waits.
	script(t, filepath.Join(bin, "uv"), `
if [ ! -e "$0.tried" ]; then : > "$0.tried"; exit 1; fi
[ "$1" != venv ] || { mkdir -p "$4/bin"; printf '#!/bin/sh\ncase "$*" in *download-files*) exit 0;; esac\nexec sleep 60\n' > "$4/bin/python"; chmod 700 "$4/bin/python"; }
`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("ACORN_LIVEKIT_URL", "ws://127.0.0.1:1")
	t.Setenv("ACORN_LIVEKIT_KEY", "k")
	t.Setenv("ACORN_LIVEKIT_SECRET", "s")
	s, _, _, err := NewSupervisor(SupervisorOptions{Store: wanting(t), DataDir: data, AcornURL: "http://127.0.0.1:1", Log: silent})
	if err != nil {
		t.Fatal(err)
	}
	s.retry = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	until(t, "set up", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.ready && s.err == ""
	})
}

// The hint in the settings is the cause, which a program tells last, and not
// one of the progress lines before it.
func TestSetupTellsTheCause(t *testing.T) {
	s := &Supervisor{dir: t.TempDir(), log: silent}
	if err := os.Mkdir(filepath.Join(s.dir, "agent"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := s.runSetup(context.Background(), "sh", "-c",
		`i=0; while [ $i -lt 200 ]; do echo "Downloading package number $i" >&2; i=$((i+1)); done; echo "error: no space left" >&2; exit 2`)
	if err == nil || !strings.HasSuffix(err.Error(), ": error: no space left") {
		t.Fatalf("got %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(s.dir, "setup.log")); !strings.Contains(string(raw), "package number 0\n") {
		t.Fatal("the log is not complete")
	}
}
