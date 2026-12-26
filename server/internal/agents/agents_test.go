package agents

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rt "acorn/internal/runtime"
)

func TestSnapshotAndOrder(t *testing.T) {
	r := snapshotRegistry()
	if len(r.Agents) < 20 {
		t.Fatalf("only %d agents", len(r.Agents))
	}
	list := append([]registryAgent(nil), r.Agents...)
	sortAgents(list)
	if list[0].ID != "claude-acp" || list[1].ID != "codex-acp" || list[2].ID != "gemini" {
		t.Errorf("order: %s %s %s", list[0].ID, list[1].ID, list[2].ID)
	}
	var claude registryAgent
	for _, a := range r.Agents {
		if a.ID == "claude-acp" {
			claude = a
		}
	}
	if claude.Distribution.Npx == nil {
		t.Error("claude-acp has no npx distribution")
	}
	if _, ok := claude.binaryFor(); !ok {
		t.Errorf("no binary for %v", platformKeys())
	}
}

func TestRegistryFallbacks(t *testing.T) {
	hits, down := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if down {
			w.WriteHeader(500)
			return
		}
		w.Write([]byte(`{"version":"1","agents":[{"id":"x","name":"X","version":"1","distribution":{}}]}`))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "r.json")
	first := func(url, path string) string {
		c := &registryCache{url: url, path: path, client: srv.Client(), background: func(func(context.Context)) { t.Error("loads a fresh list again") }}
		return c.get(t.Context()).Agents[0].ID
	}
	if id := first(srv.URL, path); id != "x" || hits != 1 {
		t.Fatal("from the network:", id, hits)
	}
	if id := first(srv.URL, path); id != "x" || hits != 1 {
		t.Fatal("from the file:", id, hits)
	}
	down = true
	c := &registryCache{url: srv.URL, path: path, client: srv.Client()}
	c.get(t.Context())
	if err := c.refresh(t.Context()); err == nil || c.get(t.Context()).Agents[0].ID != "x" {
		t.Fatal("a failed download took the list away, or was not reported:", err)
	}
	built := snapshotRegistry().Agents[0].ID
	if id := first(srv.URL, filepath.Join(t.TempDir(), "none.json")); id != built {
		t.Fatal("without network and file:", id)
	}
	if id := first("", filepath.Join(t.TempDir(), "none.json")); id != built {
		t.Fatal("offline:", id)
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
	a := registryAgent{ID: "bin-agent", Name: "Bin", Version: "1.0"}
	good := binaryTarget{Archive: srv.URL + "/a.tar.gz", Cmd: "./pkg/agent", Args: []string{"acp"}, Sha256: hex.EncodeToString(sum[:])}
	in, err := s.installBinary(context.Background(), a, good, filepath.Join(s.agentDir(a.ID), "v-1.0"))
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
	_, err = s.installBinary(context.Background(), a, bad, filepath.Join(s.agentDir(a.ID), "v-1.0-2"))
	var e *rt.Problem
	if !errors.As(err, &e) || e.Code != "checksum_mismatch" {
		t.Fatalf("got %v", err)
	}
}

// The registry names the file to run. It must lie in the folder of the version.
func TestBinaryInstallStaysInItsFolder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("#!/bin/sh\n")) }))
	defer srv.Close()
	s, _ := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: t.TempDir(), HTTPClient: srv.Client()})
	a := registryAgent{ID: "bin-agent", Name: "Bin", Version: "1.0"}
	for _, cmd := range []string{"../../../outside", "/outside", ".", ""} {
		if _, err := s.installBinary(t.Context(), a, binaryTarget{Archive: srv.URL + "/agent", Cmd: cmd}, filepath.Join(s.agentDir(a.ID), "v-1.0")); err == nil {
			t.Errorf("installed with the command %q", cmd)
		}
	}
	filepath.WalkDir(s.cfg.DataDir, func(p string, d os.DirEntry, _ error) error {
		if !d.IsDir() {
			t.Errorf("wrote %s", p)
		}
		return nil
	})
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
	list := s.List(context.Background())
	if len(list) < 20 {
		t.Fatal(len(list))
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
	if _, err := s.Factory().New(rt.Brain{Kind: "acp", AgentID: "claude-acp"}); err == nil {
		t.Error("factory should fail for uninstalled agent")
	}
}

// A list that is too old is shown at once; the new one comes beside it.
func TestOldRegistryIsNotWaitedFor(t *testing.T) {
	asked, answer := make(chan bool, 9), make(chan bool)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- true
		<-answer
		_, _ = w.Write([]byte(`{"version":"1","agents":[{"id":"new","name":"New","version":"2.0.0","distribution":{"npx":{"package":"x@2.0.0"}}}]}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "registry.json")
	if err := os.WriteFile(path, []byte(`{"version":"1","agents":[{"id":"old","name":"Old","version":"1.0.0","distribution":{"npx":{"package":"x@1.0.0"}}}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(path, long, long)
	s, err := NewService(Config{DataDir: dir, RegistryURL: srv.URL, AgentHome: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if a := s.reg.get(t.Context()).Agents; len(a) != 1 || a[0].ID != "old" {
			t.Fatalf("agents %+v", a)
		}
	}
	<-asked
	close(answer)
	waitFor(t, func() bool { return s.reg.get(t.Context()).Agents[0].ID == "new" })
	if len(asked) != 0 {
		t.Fatalf("asked %d times more", len(asked))
	}
}
