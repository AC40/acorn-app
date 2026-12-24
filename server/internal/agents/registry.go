// Package agents is the ACP agent catalog and lifecycle: the public ACP
// registry, install, auth status, sign-in flows in a PTY, model discovery,
// credential homes, and the runtime.Factory for Brain.Kind "acp".
package agents

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// DefaultRegistryURL is the public ACP registry.
const DefaultRegistryURL = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"

//go:embed registry_snapshot.json
var registrySnapshot []byte

// Featured is the order of featured agents in the catalog.
var Featured = []string{
	"claude-acp", "codex-acp", "gemini", "github-copilot-cli", "cursor",
	"opencode", "grok-build", "goose", "qwen-code", "kimi-code", "kimi",
}

// Registry is the registry document.
type Registry struct {
	Version string          `json:"version"`
	Agents  []RegistryAgent `json:"agents"`
}

// RegistryAgent is one agent in the registry.
type RegistryAgent struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Description  string       `json:"description"`
	Repository   string       `json:"repository,omitempty"`
	Website      string       `json:"website,omitempty"`
	Icon         string       `json:"icon,omitempty"`
	Distribution Distribution `json:"distribution"`
}

// Distribution lists the ways to install an agent.
type Distribution struct {
	Binary map[string]BinaryTarget `json:"binary,omitempty"`
	Npx    *PackageDist            `json:"npx,omitempty"`
	Uvx    *PackageDist            `json:"uvx,omitempty"`
}

// BinaryTarget is a downloadable archive for one platform.
type BinaryTarget struct {
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Sha256  string            `json:"sha256,omitempty"`
}

// PackageDist is an npm (npx) or PyPI (uvx) package.
type PackageDist struct {
	Package string            `json:"package"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// PlatformKeys returns registry platform keys for this machine, best first.
func PlatformKeys() []string {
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

// BinaryFor returns the binary target for this machine.
func (a RegistryAgent) BinaryFor() (BinaryTarget, bool) {
	for _, k := range PlatformKeys() {
		if t, ok := a.Distribution.Binary[k]; ok {
			return t, true
		}
	}
	return BinaryTarget{}, false
}

// ParseRegistry decodes a registry document.
func ParseRegistry(b []byte) (*Registry, error) {
	var r Registry
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if len(r.Agents) == 0 {
		return nil, fmt.Errorf("registry has no agents")
	}
	return &r, nil
}

// SnapshotRegistry is the registry embedded at build time.
func SnapshotRegistry() *Registry {
	r, err := ParseRegistry(registrySnapshot)
	if err != nil {
		panic("agents: bad embedded registry: " + err.Error())
	}
	return r
}

// registryCache fetches the registry and caches it on disk.
type registryCache struct {
	url    string
	path   string
	ttl    time.Duration
	client *http.Client
}

// load returns the registry: fresh cache, else network, else stale cache,
// else the embedded snapshot.
func (c *registryCache) load(ctx context.Context, force bool) (*Registry, string) {
	st, err := os.Stat(c.path)
	if err == nil && !force && time.Since(st.ModTime()) < c.ttl {
		if b, err := os.ReadFile(c.path); err == nil {
			if r, err := ParseRegistry(b); err == nil {
				return r, "cache"
			}
		}
	}
	if c.url != "" {
		if r, b, err := c.fetch(ctx); err == nil {
			_ = os.MkdirAll(filepath.Dir(c.path), 0o755)
			_ = os.WriteFile(c.path, b, 0o644)
			return r, "network"
		}
	}
	if b, err := os.ReadFile(c.path); err == nil {
		if r, err := ParseRegistry(b); err == nil {
			return r, "stale-cache"
		}
	}
	return SnapshotRegistry(), "snapshot"
}

func (c *registryCache) fetch(ctx context.Context) (*Registry, []byte, error) {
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
	r, err := ParseRegistry(b)
	if err != nil {
		return nil, nil, err
	}
	return r, b, nil
}

// sortAgents orders featured agents first (in Featured order), then by name.
func sortAgents(list []RegistryAgent) {
	rank := map[string]int{}
	for i, id := range Featured {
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
	for _, f := range Featured {
		if f == id {
			return true
		}
	}
	return false
}
