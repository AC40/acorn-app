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

const defaultRegistryURL = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"

//go:embed registry_snapshot.json
var registrySnapshot []byte

var featured = []string{
	"claude-acp", "codex-acp", "gemini", "github-copilot-cli", "cursor",
	"opencode", "grok-build", "goose", "qwen-code", "kimi-code", "kimi",
}

type registry struct {
	Version string          `json:"version"`
	Agents  []registryAgent `json:"agents"`
}

type registryAgent struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Description  string       `json:"description"`
	Icon         string       `json:"icon,omitempty"`
	Distribution distribution `json:"distribution"`
}

type distribution struct {
	Binary map[string]binaryTarget `json:"binary,omitempty"`
	Npx    *packageDist            `json:"npx,omitempty"`
	Uvx    *packageDist            `json:"uvx,omitempty"`
}

type binaryTarget struct {
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Sha256  string            `json:"sha256,omitempty"`
}

type packageDist struct {
	Package string            `json:"package"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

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

func (a registryAgent) binaryFor() (binaryTarget, bool) {
	for _, k := range platformKeys() {
		if t, ok := a.Distribution.Binary[k]; ok {
			return t, true
		}
	}
	return binaryTarget{}, false
}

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

func snapshotRegistry() *registry {
	r, err := parseRegistry(registrySnapshot)
	if err != nil {
		panic("agents: bad embedded registry: " + err.Error())
	}
	return r
}

const registryTTL = 6 * time.Hour

type registryCache struct {
	url        string
	path       string
	client     *http.Client
	background func(func(context.Context))

	mu      sync.Mutex
	list    *registry
	at      time.Time
	loading bool
}

func (c *registryCache) get(ctx context.Context) *registry {
	c.mu.Lock()
	if c.list == nil {
		c.readFile()
	}
	if c.list == nil && c.url != "" {
		c.mu.Unlock()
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
