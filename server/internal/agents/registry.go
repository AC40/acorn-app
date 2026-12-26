// Package agents is the ACP agent catalog and lifecycle: the public ACP
// registry, install, auth status, sign-in flows in a PTY, model discovery,
// credential homes, and the runtime.Factory for Brain.Kind "acp".
package agents

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// defaultRegistryURL is the public ACP registry.
const defaultRegistryURL = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"

//go:embed registry_snapshot.json
var registrySnapshot []byte

// featured is the order of featured agents in the catalog.
var featured = []string{
	"claude-acp", "codex-acp", "gemini", "github-copilot-cli", "cursor",
	"opencode", "grok-build", "goose", "qwen-code", "kimi-code", "kimi",
}

// registry is the registry document.
type registry struct {
	Version string          `json:"version"`
	Agents  []registryAgent `json:"agents"`
}

// registryAgent is one agent in the registry.
type registryAgent struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Description  string       `json:"description"`
	Icon         string       `json:"icon,omitempty"`
	Distribution distribution `json:"distribution"`
}

// distribution lists the ways to install an agent.
type distribution struct {
	Binary map[string]binaryTarget `json:"binary,omitempty"`
	Npx    *packageDist            `json:"npx,omitempty"`
	Uvx    *packageDist            `json:"uvx,omitempty"`
}

// binaryTarget is a downloadable archive for one platform.
type binaryTarget struct {
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Sha256  string            `json:"sha256,omitempty"`
}

// packageDist is an npm (npx) or PyPI (uvx) package.
type packageDist struct {
	Package string            `json:"package"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// platformKeys returns registry platform keys for this machine, best first.
func platformKeys() []string {
	osName := runtime.GOOS
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	if arch == "" {
		arch = runtime.GOARCH
	}
	base := osName + "-" + arch
	if osName == "linux" && isMusl() {
		return []string{base + "-musl", base}
	}
	if osName == "linux" {
		return []string{base, base + "-musl"}
	}
	return []string{base}
}

func isMusl() bool {
	m, _ := filepath.Glob("/lib/ld-musl-*")
	return len(m) > 0
}

// binaryFor returns the binary target for this machine.
func (a registryAgent) binaryFor() (binaryTarget, bool) {
	for _, k := range platformKeys() {
		if t, ok := a.Distribution.Binary[k]; ok {
			return t, true
		}
	}
	return binaryTarget{}, false
}

// parseRegistry decodes a registry document.
func parseRegistry(b []byte) (*registry, error) {
	var r registry
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if len(r.Agents) == 0 {
		return nil, fmt.Errorf("registry has no agents")
	}
	return &r, nil
}

// snapshotRegistry is the registry embedded at build time.
func snapshotRegistry() *registry {
	r, err := parseRegistry(registrySnapshot)
	if err != nil {
		panic("agents: bad embedded registry: " + err.Error())
	}
	return r
}

// registryTTL is how old the list may get before it is loaded again.
const registryTTL = 6 * time.Hour

// registryCache keeps the registry in memory and on disk.
type registryCache struct {
	url    string // "" for a server that works without the registry
	path   string
	client *http.Client
	// background runs what outlives the call that needs it.
	background func(func(context.Context))

	mu      sync.Mutex
	list    *registry // nil until the first get
	at      time.Time
	loading bool
}

// get returns the list. When it is too old, it is returned all the same, and a
// new one is loaded beside: the apps do not wait for a server on the internet.
func (c *registryCache) get(ctx context.Context) *registry {
	c.mu.Lock()
	if c.list == nil {
		c.readFile()
	}
	if c.list == nil && c.url != "" {
		c.mu.Unlock()
		// The list is for everybody, also when this caller goes away.
		_ = c.refresh(context.WithoutCancel(ctx))
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	if c.list == nil {
		c.list = snapshotRegistry()
	}
	if c.url != "" && time.Since(c.at) >= registryTTL && !c.loading {
		c.loading = true
		c.background(func(ctx context.Context) { _ = c.refresh(ctx) })
	}
	return c.list
}

// readFile takes the list from the file, however old.
func (c *registryCache) readFile() {
	st, err := os.Stat(c.path)
	if err != nil {
		return
	}
	b, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	if r, err := parseRegistry(b); err == nil {
		c.list, c.at = r, st.ModTime()
	}
}

// refresh loads the list from the registry. When that fails, the one that is
// there stays, and the next try by itself comes after registryTTL.
func (c *registryCache) refresh(ctx context.Context) error {
	r, b, err := c.fetch(ctx)
	if err != nil {
		slog.Warn("agents: load the registry", "url", c.url, "err", err)
	} else if werr := os.WriteFile(c.path, b, 0o644); werr != nil {
		slog.Warn("agents: keep the registry", "err", werr)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if r != nil {
		c.list = r
	}
	c.at, c.loading = time.Now(), false
	return err
}

func (c *registryCache) fetch(ctx context.Context) (*registry, []byte, error) {
	if c.url == "" {
		return nil, nil, errors.New("this server works without the registry")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", c.url, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "acorn-server")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, nil, fmt.Errorf("registry: HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, nil, err
	}
	r, err := parseRegistry(b)
	if err != nil {
		return nil, nil, err
	}
	return r, b, nil
}

// sortAgents orders featured agents first (in featured order), then by name.
func sortAgents(list []registryAgent) {
	rank := map[string]int{}
	for i, id := range featured {
		rank[id] = i + 1
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri, rj := rank[list[i].ID], rank[list[j].ID]
		switch {
		case ri != 0 && rj != 0:
			return ri < rj
		case ri != 0:
			return true
		case rj != 0:
			return false
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

func isFeatured(id string) bool {
	return slices.Contains(featured, id)
}
