package voice

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/features"
	"acorn/internal/store"
)

// The voice worker (Python, LiveKit Agents). It is written to
// <data>/voice/agent at every start.
//
//go:embed agent/*.py agent/requirements.txt
var agentFiles embed.FS

// Supervisor runs livekit-server and the voice worker for the server.
type Supervisor struct {
	dir     string // <data>/voice
	acorn   string // how the worker reaches Acorn (http://127.0.0.1:7777)
	domain  string // https name of the server, or ""
	secret  string // worker secret
	lk      LiveKit
	nodeIP  string
	lkBin   string // livekit-server, found by setup
	ownLK   bool   // false: LiveKit runs elsewhere (ACORN_LIVEKIT_URL)
	log     *slog.Logger
	lkPorts lkPorts
	store   *store.Store
	retry   time.Duration // how long a setup that failed waits before the next try

	mu     sync.Mutex
	step   string // setup step in progress
	err    string // setup failed
	ready  bool   // setup done
	lkProc *process
	wProc  *process
}

type lkPorts struct{ http, tcp, udp int }

// SupervisorOptions configure the supervisor.
type SupervisorOptions struct {
	Store    *store.Store
	DataDir  string
	AcornURL string
	// Domain is the https name of the server ("" without one). Apps then join
	// calls through it, and LiveKit's own port stays on this machine.
	Domain string
	Log    *slog.Logger
}

// NewSupervisor prepares (but does not start) voice mode's processes and
// returns the LiveKit settings and worker secret the Service needs.
func NewSupervisor(o SupervisorOptions) (*Supervisor, LiveKit, string, error) {
	deps.Check("voice supervisor", o, "Log")
	dir := filepath.Join(o.DataDir, "voice")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, LiveKit{}, "", err
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	// ACORN_VOICE_PORT moves all four ports: LiveKit (port), its TCP and
	// UDP media ports (port+1, port+2) and the worker's health page (port+3).
	base := 7880
	if p, err := strconv.Atoi(os.Getenv("ACORN_VOICE_PORT")); err == nil && p > 0 && p < 65530 {
		base = p
	}
	s := &Supervisor{store: o.Store, dir: dir, acorn: o.AcornURL, domain: o.Domain, log: o.Log, retry: time.Minute, lkPorts: lkPorts{base, base + 1, base + 2}}
	s.secret = randomHex(32)

	if url := os.Getenv("ACORN_LIVEKIT_URL"); url != "" {
		s.lk = LiveKit{URL: url, ClientURL: os.Getenv("ACORN_LIVEKIT_CLIENT_URL"), APIKey: os.Getenv("ACORN_LIVEKIT_KEY"), APISecret: os.Getenv("ACORN_LIVEKIT_SECRET")}
		if s.lk.ClientURL == "" {
			s.lk.ClientURL = url
		}
		if s.lk.APIKey == "" || s.lk.APISecret == "" {
			return nil, LiveKit{}, "", errors.New("ACORN_LIVEKIT_URL needs ACORN_LIVEKIT_KEY and ACORN_LIVEKIT_SECRET")
		}
		return s, s.lk, s.secret, nil
	}
	s.ownLK = true
	keys, err := s.keys()
	if err != nil {
		return nil, LiveKit{}, "", err
	}
	s.lk = LiveKit{URL: fmt.Sprintf("ws://127.0.0.1:%d", s.lkPorts.http), ClientURL: os.Getenv("ACORN_LIVEKIT_CLIENT_URL"),
		ClientPort: fmt.Sprint(s.lkPorts.http), APIKey: keys.Key, APISecret: keys.Secret}
	if o.Domain != "" && s.lk.ClientURL == "" {
		s.lk.ClientURL = "wss://" + o.Domain
	}
	return s, s.lk, s.secret, nil
}

// LocalURL is LiveKit's address on this machine.
func (s *Supervisor) LocalURL() string { return s.lk.URL }

type lkKeys struct {
	Key    string `json:"key"`
	Secret string `json:"secret"`
}

// keys returns the LiveKit API key pair, made once and kept in the data folder.
func (s *Supervisor) keys() (lkKeys, error) {
	path := filepath.Join(s.dir, "livekit-keys.json")
	var k lkKeys
	if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &k) == nil && k.Key != "" && k.Secret != "" {
		return k, nil
	}
	k = lkKeys{Key: "acorn" + randomHex(6), Secret: randomHex(32)}
	raw, _ := json.Marshal(k)
	return k, os.WriteFile(path, raw, 0o600)
}

// Status is voice mode's state for the apps.
func (s *Supervisor) Status() Status {
	s.mu.Lock()
	step, errText, ready := s.step, s.err, s.ready
	lkp, wp := s.lkProc, s.wProc
	s.mu.Unlock()
	if errText != "" {
		return Status{State: "error", Message: domain.Ptr("Voice mode could not be set up on the server."), Hint: domain.Ptr(errText)}
	}
	if !ready {
		if step == "" {
			step = "Starting…"
		}
		return Status{State: "setting_up", Message: domain.Ptr("Voice mode is being set up on the server."), Detail: domain.Ptr(step)}
	}
	if lkp != nil {
		if ok, e := lkp.state(); !ok {
			return Status{State: "error", Message: domain.Ptr("The LiveKit server is not running."), Hint: domain.Ptr(lastLine(e, filepath.Join(s.dir, "livekit.log")))}
		}
	}
	if ok, e := wp.state(); !ok {
		return Status{State: "error", Message: domain.Ptr("The voice worker is not running."), Hint: domain.Ptr(lastLine(e, filepath.Join(s.dir, "worker.log")))}
	}
	return Status{State: "ready"}
}

func lastLine(fallback, logPath string) string {
	f, err := os.Open(logPath)
	if err != nil {
		return fallback
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 4096 {
		_, _ = f.Seek(st.Size()-4096, io.SeekStart)
	}
	last := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			last = l
		}
	}
	if last == "" {
		return fallback
	}
	return "See " + logPath + ": " + last
}

func (s *Supervisor) setStep(step string) {
	s.mu.Lock()
	s.step = step
	s.mu.Unlock()
	if step != "" {
		s.log.Info("voice: " + step)
	}
}

func (s *Supervisor) fail(err error) {
	s.mu.Lock()
	s.err = err.Error()
	s.mu.Unlock()
	s.log.Warn("voice: setup failed", "err", err)
}

// wanted reports whether anybody can use calls: the chosen providers of speech
// are set up, and voice is on.
func wanted(ctx context.Context, st *store.Store) bool {
	set, err := readSettings(ctx, st)
	return err == nil && missing(ctx, st, set) == nil && features.On(ctx, st, features.Voice)
}

// Run sets voice mode up (once) and keeps its processes running until ctx ends.
// It waits until somebody wants calls: the programs need 500 MB of disk and
// memory all the time, and calls do nothing without a provider of speech.
func (s *Supervisor) Run(ctx context.Context) {
	for !wanted(ctx, s.store) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
	// Often it is only the internet connection: try again, less and less often.
	for wait := s.retry; ; wait = min(2*wait, time.Hour) {
		err := s.setup(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		s.fail(err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		s.mu.Lock()
		s.err = ""
		s.mu.Unlock()
	}
	var wg sync.WaitGroup
	if s.ownLK {
		lkp := &process{name: "livekit-server", log: s.log, out: s.logFile("livekit.log"), cmd: func() *exec.Cmd {
			return exec.CommandContext(ctx, s.lkBin, "--config", filepath.Join(s.dir, "livekit.yaml"))
		}}
		s.mu.Lock()
		s.lkProc = lkp
		s.mu.Unlock()
		wg.Add(1)
		go func() { defer wg.Done(); lkp.run(ctx) }()
	}
	wp := &process{name: "voice worker", log: s.log, out: s.logFile("worker.log"), cmd: func() *exec.Cmd {
		c := exec.CommandContext(ctx, s.venvPython(), filepath.Join(s.dir, "agent", "acorn_voice.py"), "start")
		c.Dir = filepath.Join(s.dir, "agent")
		c.Env = append(os.Environ(),
			"LIVEKIT_URL="+s.lk.URL, "LIVEKIT_API_KEY="+s.lk.APIKey, "LIVEKIT_API_SECRET="+s.lk.APISecret,
			"ACORN_URL="+s.acorn, "ACORN_VOICE_SECRET="+s.secret, "ACORN_VOICE_AGENT="+AgentName,
			"ACORN_VOICE_WORKER_PORT="+strconv.Itoa(s.lkPorts.http+3), "PYTHONUNBUFFERED=1")
		return c
	}}
	s.mu.Lock()
	s.wProc = wp
	s.ready = true
	s.step = ""
	s.mu.Unlock()
	wg.Add(1)
	go func() { defer wg.Done(); wp.run(ctx) }()
	wg.Wait()
}

// setup writes the LiveKit config, finds or downloads livekit-server,
// writes the worker and installs its Python packages (first start only,
// or after the worker's requirements changed).
func (s *Supervisor) setup(ctx context.Context) error {
	if s.ownLK {
		s.setStep("Checking the LiveKit server…")
		bin, err := s.livekitBinary(ctx)
		if err != nil {
			return err
		}
		s.lkBin = bin
		s.nodeIP = nodeIP(s.domain)
		if err := os.WriteFile(filepath.Join(s.dir, "livekit.yaml"), []byte(s.livekitConfig()), 0o600); err != nil {
			return err
		}
	}
	s.setStep("Writing the voice worker…")
	stamp, err := s.writeAgent()
	if err != nil {
		return err
	}
	if old, _ := os.ReadFile(filepath.Join(s.dir, "venv.stamp")); string(old) == stamp {
		if _, err := os.Stat(s.venvPython()); err == nil {
			return nil
		}
	}
	uv, err := s.uvBinary(ctx)
	if err != nil {
		return err
	}
	venv := filepath.Join(s.dir, "venv")
	if _, err := os.Stat(s.venvPython()); err != nil {
		s.setStep("Making a Python environment…")
		// uv downloads a Python when the machine has none that fits.
		if err := s.runSetup(ctx, uv, "venv", "--python", "3.12", venv); err != nil {
			return fmt.Errorf("making the Python environment failed: %w", err)
		}
	}
	s.setStep("Installing the voice packages (a few minutes, once)…")
	if err := s.runSetup(ctx, uv, "pip", "install", "--python", s.venvPython(), "-r", filepath.Join(s.dir, "agent", "requirements.txt")); err != nil {
		return fmt.Errorf("installing the voice packages failed: %w", err)
	}
	s.setStep("Downloading the turn detection models…")
	if err := s.runSetup(ctx, s.venvPython(), filepath.Join(s.dir, "agent", "acorn_voice.py"), "download-files"); err != nil {
		return fmt.Errorf("downloading the voice models failed: %w", err)
	}
	return os.WriteFile(filepath.Join(s.dir, "venv.stamp"), []byte(stamp), 0o600)
}

func (s *Supervisor) venvPython() string { return filepath.Join(s.dir, "venv", "bin", "python") }

func (s *Supervisor) logFile(name string) *logFile {
	return &logFile{path: filepath.Join(s.dir, name), log: s.log}
}

// runSetup runs one step of the setup. Its error ends with the last line the
// program wrote about it.
func (s *Supervisor) runSetup(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = filepath.Join(s.dir, "agent")
	out := s.logFile("setup.log")
	defer out.Close()
	fmt.Fprintf(out, "\n$ %s %s  (%s)\n", name, strings.Join(args, " "), time.Now().Format(time.RFC3339))
	tail := &tailWriter{max: 2000}
	c.Stdout = out
	c.Stderr = io.MultiWriter(out, tail)
	if err := c.Run(); err != nil {
		return tail.explain(err)
	}
	return nil
}

// writeAgent writes the embedded worker files and returns a stamp of the
// requirements (a change means a new pip install).
func (s *Supervisor) writeAgent() (string, error) {
	dst := filepath.Join(s.dir, "agent")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return "", err
	}
	h := sha256.New()
	err := fs.WalkDir(agentFiles, "agent", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := agentFiles.ReadFile(path)
		if err != nil {
			return err
		}
		if filepath.Base(path) == "requirements.txt" {
			h.Write(raw)
		}
		return os.WriteFile(filepath.Join(dst, filepath.Base(path)), raw, 0o600)
	})
	return hex.EncodeToString(h.Sum(nil)), err
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
