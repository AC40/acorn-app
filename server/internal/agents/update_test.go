package agents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"acorn/internal/domain"
	rt "acorn/internal/runtime"
)

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.10.0", "0.9.2", true}, {"0.9.2", "0.10.0", false}, {"1.0.0", "1.0.0", false},
		{"v1.0.1", "1.0.0", true}, {"1.0", "1.0.0", false}, {"1.0.0", "1.0.0-beta.2", true},
		{"1.0.0-beta.10", "1.0.0-beta.9", true}, {"1.0.0-beta", "1.0.0", false},
		{"1.0.0+b2", "1.0.0+b1", false}, {"", "1.0.0", false}, {"nightly-7", "nightly-6", true},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// goodAgent answers initialize and session/new; it goes on until its input ends.
const goodAgent = `#!/bin/sh
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
  *'"initialize"'*) echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{\"protocolVersion\":1,\"agentCapabilities\":{}}}" ;;
  *'"session/new"'*) echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{\"sessionId\":\"s1\"}}" ;;
  *) [ -z "$id" ] || echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{}}" ;;
  esac
done
`

const brokenAgent = "#!/bin/sh\necho 'no such module' >&2\nexit 1\n"

// updateRig is a service with one agent, "x" unless id says otherwise, whose
// newest version can change.
type updateRig struct {
	*Service
	t    *testing.T
	id   string
	mu   sync.Mutex
	auto bool
	news []string // ids of OnUpdated
	srv  *httptest.Server
	body map[string][]byte
}

func newUpdateRig(t *testing.T) *updateRig {
	r := &updateRig{t: t, id: "x", body: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		w.Write(r.body[strings.TrimSuffix(strings.TrimPrefix(q.URL.Path, "/"), ".tar.gz")])
	}))
	t.Cleanup(r.srv.Close)
	s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: r.srv.URL + "/registry.json", AgentHome: t.TempDir(), HTTPClient: r.srv.Client(), ProbeTimeout: 20 * time.Second,
		AutoUpdate: func(context.Context) bool { r.mu.Lock(); defer r.mu.Unlock(); return r.auto },
		OnUpdated:  func(id string) { r.mu.Lock(); r.news = append(r.news, id); r.mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	r.Service = s
	return r
}

// installNow installs the newest version and waits for it.
func (r *updateRig) installNow() {
	r.t.Helper()
	a, _ := r.find(context.Background(), r.id)
	if err := r.install(context.Background(), a); err != nil {
		r.t.Fatal(err)
	}
}

// release makes version the newest one.
func (r *updateRig) release(version, script string) {
	r.mu.Lock()
	r.body[version] = tarGz(r.t, map[string]string{"agent": script})
	r.mu.Unlock()
	bin := map[string]binaryTarget{}
	for _, k := range platformKeys() {
		bin[k] = binaryTarget{Archive: r.srv.URL + "/" + version + ".tar.gz", Cmd: "./agent"}
	}
	list, _ := json.Marshal(registry{Agents: []registryAgent{{ID: r.id, Name: "X", Version: version, Distribution: distribution{Binary: bin}}}})
	r.mu.Lock()
	r.body["registry.json"] = list
	r.mu.Unlock()
	if err := r.reg.refresh(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *updateRig) info() domain.AgentInfo {
	i, err := r.Get(context.Background(), r.id)
	if err != nil {
		r.t.Fatal(err)
	}
	return i
}

func (r *updateRig) versions() []string {
	l, _ := filepath.Glob(filepath.Join(r.agentDir(r.id), "*-*"))
	for i := range l {
		l[i] = filepath.Base(l[i])
	}
	return l
}

func TestUpdateKeepsTheVersionInUse(t *testing.T) {
	r, ctx := newUpdateRig(t), context.Background()
	r.release("1.0.0", goodAgent)
	r.installNow()
	if i := r.info(); i.UpdateAvailable || i.InstalledVersion != "1.0.0" || !i.Ready {
		t.Fatalf("%+v", i)
	}
	if err := r.updateWait(ctx, "x"); err == nil {
		t.Fatal("updated an agent that is up to date")
	}

	bot, err := r.Factory().New(rt.Brain{Kind: "acp", AgentID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := bot.Open(ctx, rt.SessionConfig{BotID: "b", WorkDir: t.TempDir(), Env: map[string]string{"HOME": t.TempDir()}}, nullHost{}); err != nil {
		t.Fatal(err)
	}
	before := r.InstalledVersion("x")
	r.release("1.1.0", goodAgent)
	if i := r.info(); !i.UpdateAvailable || i.Version != "1.1.0" || !i.Ready {
		t.Fatalf("%+v", i)
	}
	if err := r.updateWait(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if i := r.info(); i.UpdateAvailable || i.Updating || i.InstalledVersion != "1.1.0" || !i.Ready || i.UpdateError != nil {
		t.Fatalf("%+v", i)
	}
	if r.InstalledVersion("x") == before || len(r.news) != 1 {
		t.Fatal("nobody hears of the update")
	}
	if v := r.versions(); len(v) != 2 {
		t.Fatalf("the version of the running bot is gone: %v", v)
	}
	bot.Close()
	bot.Close() // once more does no harm
	waitFor(t, func() bool { v := r.versions(); return len(v) == 1 && v[0] == "v-1.1.0" })
}

func TestFailedUpdateChangesNothing(t *testing.T) {
	r, ctx := newUpdateRig(t), context.Background()
	r.release("1.0.0", goodAgent)
	r.installNow()
	r.release("2.0.0", brokenAgent)
	if err := r.updateWait(ctx, "x"); err == nil {
		t.Fatal("a broken version was installed")
	}
	i := r.info()
	if i.InstalledVersion != "1.0.0" || !i.UpdateAvailable || i.Updating || !i.Ready || i.LastError != nil {
		t.Fatalf("%+v", i)
	}
	if i.UpdateError == nil || !strings.Contains(*i.UpdateError, "Version 2.0.0 does not start") {
		t.Fatalf("no reason: %v", i.UpdateError)
	}
	waitFor(t, func() bool { v := r.versions(); return len(v) == 1 && v[0] == "v-1.0.0" })
	r.release("2.0.1", goodAgent)
	if err := r.updateWait(ctx, "x"); err != nil || r.info().UpdateError != nil {
		t.Fatal(err, r.info().UpdateError)
	}
}

// Agents that an earlier Acorn installed straight into the folder.
func TestUpdateOfAFlatInstall(t *testing.T) {
	r, ctx := newUpdateRig(t), context.Background()
	dir := r.agentDir("x")
	os.MkdirAll(filepath.Join(dir, "node_modules", ".bin"), 0o755)
	os.WriteFile(filepath.Join(dir, "node_modules", ".bin", "x"), []byte(goodAgent), 0o755)
	os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, "models.json"), []byte("[]"), 0o644)
	if err := r.writeInstall(install{ID: "x", Version: "0.9.0", Type: "npx", Command: filepath.Join(dir, "node_modules", ".bin", "x")}); err != nil {
		t.Fatal(err)
	}
	r.release("1.0.0", goodAgent)
	_, release, ok := r.use("x")
	if !ok {
		t.Fatal("not installed")
	}
	if err := r.updateWait(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"node_modules", "package.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatal("in use, but gone:", f)
		}
	}
	release()
	waitFor(t, func() bool {
		_, a := os.Stat(filepath.Join(dir, "node_modules"))
		_, b := os.Stat(filepath.Join(dir, "package.json"))
		return a != nil && b != nil
	})
	if _, err := os.Stat(filepath.Join(dir, "models.json")); err != nil {
		t.Fatal("removed a file that is no version")
	}
}

func TestAutoUpdateWaitsADay(t *testing.T) {
	r, ctx, now := newUpdateRig(t), context.Background(), time.Now()
	r.release("1.0.0", goodAgent)
	r.installNow()
	r.release("1.1.0", goodAgent)
	r.updateDue(ctx, now)
	r.updateDue(ctx, now.Add(25*time.Hour))
	if v := r.info().InstalledVersion; v != "1.0.0" {
		t.Fatal("updated although it is off:", v)
	}
	r.mu.Lock()
	r.auto = true
	r.mu.Unlock()
	r.release("1.2.0", brokenAgent) // the day starts again
	r.updateDue(ctx, now.Add(26*time.Hour))
	if v := r.info(); v.UpdateError != nil {
		t.Fatal("tried on the first day")
	}
	for i := range 4 { // tried twice, a day apart
		r.updateDue(ctx, now.Add(time.Duration(51+25*i)*time.Hour))
	}
	if v := r.info(); v.InstalledVersion != "1.0.0" || v.UpdateError == nil {
		t.Fatalf("%+v", v)
	}
	b, _ := os.ReadFile(r.releasesPath())
	if !strings.Contains(string(b), `"tries": 2`) {
		t.Fatal(string(b))
	}
	r.release("1.3.0", goodAgent)
	r.updateDue(ctx, now.Add(200*time.Hour))
	r.updateDue(ctx, now.Add(225*time.Hour))
	if v := r.info(); v.InstalledVersion != "1.3.0" || v.UpdateError != nil {
		t.Fatalf("%+v", v)
	}
}

func TestCheckUpdatesWithoutARegistry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	for url, reason := range map[string]string{"-": "works without the registry", srv.URL: "HTTP 503"} {
		s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: url, AgentHome: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CheckUpdates(context.Background()); err == nil || !strings.Contains(err.Error(), "could not be loaded") || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: %v", url, err)
		}
		if len(s.List(context.Background())) == 0 {
			t.Errorf("%s: no agents", url)
		}
	}
}

func TestCloseEndsBackgroundWork(t *testing.T) {
	r := newUpdateRig(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	r.release("1.0.0", "#!/bin/sh\necho $$ > "+pidFile+"\nsleep 60\n")
	if err := r.Install(context.Background(), r.id); err != nil {
		t.Fatal(err)
	}
	var pid int
	waitFor(t, func() bool {
		b, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return pid > 0
	})
	start := time.Now()
	r.Close()
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("took %v", d)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Error("the agent of the probe is still there")
	}
}

func TestStoppedToolLeavesNoPrograms(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := run(ctx, os.Environ(), t.TempDir(), "sh", "-c", "sleep 60 & wait"); err == nil {
		t.Fatal("no error")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("waited %v for a program that the tool had started", d)
	}
}

// A manifest whose program lies elsewhere (a copied data folder) does not say
// which version is in use.
func TestPruneKeepsWhatItCannotJudge(t *testing.T) {
	r := newUpdateRig(t)
	os.MkdirAll(filepath.Join(r.agentDir("x"), "v-1.0.0"), 0o755)
	if err := r.writeInstall(install{ID: "x", Version: "1.0.0", Command: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	r.prune("x")
	if v := r.versions(); len(v) != 1 {
		t.Fatal(v)
	}
}
