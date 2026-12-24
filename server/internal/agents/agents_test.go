package agents

import (
	rt "acorn/internal/runtime"
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSnapshotAndOrder(t *testing.T) {
	r := SnapshotRegistry()
	if len(r.Agents) < 20 {
		t.Fatalf("only %d agents", len(r.Agents))
	}
	list := append([]RegistryAgent(nil), r.Agents...)
	sortAgents(list)
	if list[0].ID != "claude-acp" || list[1].ID != "codex-acp" || list[2].ID != "gemini" {
		t.Errorf("order: %s %s %s", list[0].ID, list[1].ID, list[2].ID)
	}
	var claude RegistryAgent
	for _, a := range r.Agents {
		if a.ID == "claude-acp" {
			claude = a
		}
	}
	if claude.Distribution.Npx == nil {
		t.Error("claude-acp has no npx distribution")
	}
	if _, ok := claude.BinaryFor(); !ok {
		t.Errorf("no binary for %v", PlatformKeys())
	}
}

func TestRegistryFallbacks(t *testing.T) {
	dir := t.TempDir()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"version":"1","agents":[{"id":"x","name":"X","version":"1","distribution":{}}]}`))
	}))
	defer srv.Close()
	c := &registryCache{url: srv.URL, path: filepath.Join(dir, "r.json"), ttl: time.Hour, client: srv.Client()}
	r, src := c.load(context.Background(), false)
	if src != "network" || r.Agents[0].ID != "x" {
		t.Fatal(src)
	}
	_, src = c.load(context.Background(), false)
	if src != "cache" || hits != 1 {
		t.Fatal(src, hits)
	}
	srv.Close()
	_, src = c.load(context.Background(), true)
	if src != "stale-cache" {
		t.Fatal(src)
	}
	c2 := &registryCache{url: "", path: filepath.Join(dir, "none.json"), ttl: time.Hour}
	if _, src := c2.load(context.Background(), false); src != "snapshot" {
		t.Fatal(src)
	}
}

func TestLinkCredentials(t *testing.T) {
	agentHome, botHome := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(agentHome, ".claude"), 0o755)
	os.WriteFile(filepath.Join(agentHome, ".claude.json"), []byte("{}"), 0o644)
	os.MkdirAll(filepath.Join(agentHome, ".config", "github-copilot"), 0o755)
	os.MkdirAll(filepath.Join(botHome, ".codex"), 0o755) // bot's own: keep
	os.MkdirAll(filepath.Join(agentHome, ".codex"), 0o755)
	if err := LinkCredentials(agentHome, botHome); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".claude", ".config/github-copilot"} {
		target, err := os.Readlink(filepath.Join(botHome, p))
		if err != nil || target != filepath.Join(agentHome, p) {
			t.Errorf("%s → %q %v", p, target, err)
		}
	}
	// .claude.json is the bot's own copy (Claude rewrites it with rename).
	fi, err := os.Lstat(filepath.Join(botHome, ".claude.json"))
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Errorf(".claude.json should be a copy: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(filepath.Join(botHome, ".claude.json")); string(b) != "{}" {
		t.Errorf(".claude.json copy = %q", b)
	}
	// An old link is replaced by a copy.
	os.Remove(filepath.Join(botHome, ".claude.json"))
	os.Symlink(filepath.Join(agentHome, ".claude.json"), filepath.Join(botHome, ".claude.json"))
	if err := LinkCredentials(agentHome, botHome); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(filepath.Join(botHome, ".claude.json")); fi.Mode()&os.ModeSymlink != 0 {
		t.Error("old .claude.json link was not replaced")
	}
	if fi, _ := os.Lstat(filepath.Join(botHome, ".codex")); fi.Mode()&os.ModeSymlink != 0 {
		t.Error("replaced the bot's own .codex")
	}
	if err := LinkCredentials(agentHome, botHome); err != nil {
		t.Fatal("not idempotent:", err)
	}
}

func tarGz(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestBinaryInstallChecksum(t *testing.T) {
	archive := tarGz(t, map[string]string{"pkg/agent": "#!/bin/sh\necho hi\n"})
	sum := sha256.Sum256(archive)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	defer srv.Close()
	s, _ := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: t.TempDir(), HTTPClient: srv.Client()})
	a := RegistryAgent{ID: "bin-agent", Name: "Bin", Version: "1.0"}
	good := BinaryTarget{Archive: srv.URL + "/a.tar.gz", Cmd: "./pkg/agent", Args: []string{"acp"}, Sha256: hex.EncodeToString(sum[:])}
	in, err := s.installBinary(context.Background(), a, good, filepath.Join(s.agentDir(a.ID), "v-1.0"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.writeInstall(*in); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.readInstall("bin-agent"); !ok || got.Command != in.Command || got.Args[0] != "acp" {
		t.Fatalf("%+v %v", got, ok)
	}
	bad := good
	bad.Sha256 = strings.Repeat("0", 64)
	_, err = s.installBinary(context.Background(), a, bad, filepath.Join(s.agentDir(a.ID), "v-1.0-2"), nil)
	var e *Error
	if !asErr(err, &e) || e.Code != "checksum_mismatch" {
		t.Fatalf("got %v", err)
	}
}

func asErr(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}

func TestNpmBin(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "node_modules", "@scope", "thing-acp")
	os.MkdirAll(pkg, 0o755)
	os.MkdirAll(filepath.Join(dir, "node_modules", ".bin"), 0o755)
	os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"name":"@scope/thing-acp","bin":{"other":"x.js","thing-acp":"dist/index.js"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "node_modules", ".bin", "thing-acp"), []byte(""), 0o755)
	p, err := npmBin(dir, "@scope/thing-acp")
	if err != nil || filepath.Base(p) != "thing-acp" {
		t.Fatal(p, err)
	}
	if n, v := splitPackage("@scope/thing-acp@1.2.3"); n != "@scope/thing-acp" || v != "1.2.3" {
		t.Fatal(n, v)
	}
}

func TestLoginFlowPasteCode(t *testing.T) {
	script := filepath.Join(t.TempDir(), "login.sh")
	os.WriteFile(script, []byte(`#!/bin/sh
printf '\033[1mOpening browser…\033[0m\r\n'
printf 'If the browser did not open, visit:\r\nhttps://example.com/oauth/authorize?code=true&client_id=abc\r\n'
printf 'Paste code here if prompted > '
read line
if [ "$line" = "good-code" ]; then echo "Login successful"; exit 0; fi
echo "Invalid code"; exit 1
`), 0o755)
	var mu sync.Mutex
	var updates []LoginFlow
	done := make(chan LoginFlow, 1)
	p, err := startLogin("lf1", "x", LoginSpec{Command: script, Env: os.Environ()}, func(f LoginFlow) {
		mu.Lock()
		updates = append(updates, f)
		mu.Unlock()
	}, func(f LoginFlow) { done <- f })
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return p.snapshot().NeedsInput })
	f := p.snapshot()
	if f.State != LoginWaitingUser || f.URL == nil || *f.URL != "https://example.com/oauth/authorize?code=true&client_id=abc" || f.UserCode != nil {
		t.Fatalf("%+v", f)
	}
	if !strings.Contains(*f.InputPrompt, "Paste code here") || strings.Contains(f.Output, "\x1b") {
		t.Errorf("prompt %q output %q", *f.InputPrompt, f.Output)
	}
	if err := p.input("good-code"); err != nil {
		t.Fatal(err)
	}
	select {
	case f = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("flow did not end")
	}
	if f.State != LoginSucceeded {
		t.Fatalf("%+v", f)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(updates) < 2 || updates[len(updates)-1].State != LoginSucceeded {
		t.Errorf("updates: %d", len(updates))
	}
}

func TestLoginFlowDeviceCodeAndCancel(t *testing.T) {
	script := filepath.Join(t.TempDir(), "login.sh")
	os.WriteFile(script, []byte(`#!/bin/sh
echo "1. Open this link in your browser and sign in to your account"
echo "   https://auth.openai.com/codex/device"
echo "2. Enter this one-time code (expires in 15 minutes)"
echo "   6Y6U-QPXNL"
sleep 60
`), 0o755)
	p, err := startLogin("lf2", "x", LoginSpec{Command: script, Env: os.Environ()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return p.snapshot().UserCode != nil })
	f := p.snapshot()
	if *f.URL != "https://auth.openai.com/codex/device" || *f.UserCode != "6Y6U-QPXNL" || f.NeedsInput {
		t.Fatalf("%+v", f)
	}
	p.finish(LoginCancelled, "cancelled")
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("process not stopped")
	}
	if p.snapshot().State != LoginCancelled {
		t.Fatal(p.snapshot().State)
	}
}

func TestLoginFlowCheckFile(t *testing.T) {
	home := t.TempDir()
	cred := filepath.Join(home, "creds.json")
	script := filepath.Join(t.TempDir(), "login.sh")
	os.WriteFile(script, []byte(`#!/bin/sh
echo "Please visit https://accounts.google.com/o/oauth2/v2/auth?x=1"
echo "Enter the authorization code:"
read line
echo '{"t":1}' > "`+cred+`"
sleep 60
`), 0o755)
	done := make(chan LoginFlow, 1)
	p, err := startLogin("lf3", "x", LoginSpec{Command: script, Env: os.Environ(), Check: func() bool { _, err := os.Stat(cred); return err == nil }}, nil, func(f LoginFlow) { done <- f })
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return p.snapshot().NeedsInput })
	p.input("abc")
	select {
	case f := <-done:
		if f.State != LoginSucceeded {
			t.Fatalf("%+v", f)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("not detected")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func TestServiceListOffline(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(`{"x":1}`), 0o600)
	s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: home})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.List(context.Background())
	if err != nil || len(list) < 20 {
		t.Fatal(err, len(list))
	}
	if list[0].ID != "claude-acp" || !list[0].Featured || list[0].Installed {
		t.Errorf("%+v", list[0])
	}
	if list[1].ID != "codex-acp" || list[1].Auth != "ok" || list[1].Ready {
		t.Errorf("codex: %+v", list[1])
	}
	b, _ := json.Marshal(list[0])
	for _, k := range []string{`"icon":`, `"authMethods":[]`, `"models":[]`, `"lastError":null`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("json missing %s: %s", k, b)
		}
	}
	if _, err := s.Get(context.Background(), "nope"); err == nil {
		t.Error("want not found")
	}
	if _, err := s.Factory().New(runtimeBrain("claude-acp")); err == nil {
		t.Error("factory should fail for uninstalled agent")
	}
}

func runtimeBrain(id string) rtBrain { return rtBrain{Kind: "acp", AgentID: id} }

type rtBrain = rt.Brain

func TestCredChangedIgnoresOldFile(t *testing.T) {
	home := t.TempDir()
	cred := filepath.Join(home, ".claude", ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(cred), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cred, []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	check := profiles["claude-acp"].credChanged(home)
	if check() {
		t.Fatal("an existing sign-in counted as a new one")
	}
	if err := os.WriteFile(cred, []byte(`{"new":"signed in"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !check() {
		t.Fatal("a new sign-in was not seen")
	}
}

// An agent that refused its account at the last probe stays "required",
// although its credential file is there (Gemini CLI with a personal Google
// account); a credential file written after that probe counts again.
func TestProbeResultBeatsCredentialFile(t *testing.T) {
	home := t.TempDir()
	cred := filepath.Join(home, ".codex", "auth.json")
	os.MkdirAll(filepath.Dir(cred), 0o755)
	os.WriteFile(cred, []byte(`{"x":1}`), 0o600)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(cred, old, old)
	s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: home})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.st("codex-acp").auth = "required"
	s.st("codex-acp").authCheckedAt = time.Now()
	s.mu.Unlock()
	info, _ := s.Get(context.Background(), "codex-acp")
	if info.Auth != "required" {
		t.Errorf("auth = %q, want required", info.Auth)
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(cred, later, later)
	info, _ = s.Get(context.Background(), "codex-acp")
	if info.Auth != "ok" {
		t.Errorf("after a new sign-in auth = %q, want ok", info.Auth)
	}
	if !agentSays("This client is no longer supported for Gemini Code Assist for individuals. To continue using Gemini, please migrate") || agentSays("the agent reports that nobody is signed in") {
		t.Error("agentSays")
	}
}

// An agent with no known credential file (Antigravity) becomes ready once a
// bot opens a session with it, and the startup check leaves it alone then.
func TestOpenedSessionMarksAgentReady(t *testing.T) {
	data := t.TempDir()
	s, err := NewService(Config{DataDir: data, RegistryURL: "-", AgentHome: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := "antigravity-acp"
	if _, ok := s.find(ctx, id); !ok {
		t.Skip("antigravity-acp is not in the registry snapshot")
	}
	os.MkdirAll(s.agentDir(id), 0o755)
	if err := s.writeInstall(Install{ID: id, Version: "1", Type: "binary", Command: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	info, _ := s.Get(ctx, id)
	if !info.Installed || info.Ready || info.Auth != "unknown" {
		t.Fatalf("before: %+v", info)
	}
	s.markSignedIn(id)
	info, _ = s.Get(ctx, id)
	if !info.Ready || info.Auth != "ok" {
		t.Fatalf("after opening a session: %+v", info)
	}
	s.CheckInstalled(ctx) // must not probe /bin/sh: the agent was checked
	info, _ = s.Get(ctx, id)
	if !info.Ready || info.LastError != nil {
		t.Fatalf("after the startup check: %+v", info)
	}
}
