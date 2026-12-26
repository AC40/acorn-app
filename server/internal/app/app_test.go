package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/store"
)

type bearer struct {
	tok  string
	base http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return b.base.RoundTrip(r)
}

// TestFullWiring checks the services acorn serve builds: the Acorn MCP
// endpoint with bot-token auth, the connection catalog, providers, brains
// and the acorn helper link.
func TestFullWiring(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	data := t.TempDir()
	a, err := New(ctx, Options{DataDir: data, Sealer: store.NewDevSealer(), Full: true, RegistryURL: "-",
		AgentHome: t.TempDir(), SandboxMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Engine.Stop()
	srv := httptest.NewServer(a.API.Handler())
	defer srv.Close()

	if fi, err := os.Lstat(filepath.Join(BinDir(data), "acorn")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("acorn helper link: %v", err)
	}
	brain := &domain.Brain{Kind: "acp", AgentID: "claude-acp"}
	bot, err := a.Bots.Create(ctx, domain.BotInput{Name: domain.Ptr("Ann"), Brain: brain})
	if err != nil {
		t.Fatal(err)
	}
	other, err := a.Bots.Create(ctx, domain.BotInput{Name: domain.Ptr("Bob"), Brain: brain})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := a.Tokens.Token(ctx, bot.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Without a token: 401.
	resp, err := http.Post(srv.URL+"/mcp/bots/"+bot.ID, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("no token: %d", resp.StatusCode)
	}

	connect := func(path string) (*mcp.ClientSession, error) {
		c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		hc := &http.Client{Transport: bearer{tok, http.DefaultTransport}}
		return c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + path, HTTPClient: hc, DisableStandaloneSSE: true}, nil)
	}
	cs, err := connect("/mcp/bots/" + bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range tools.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"memory_save", "memory_search", "notify_user", "routine_create", "secrets_list"} {
		if !names[want] {
			t.Errorf("missing tool %s (have %v)", want, names)
		}
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "memory_save", Arguments: map[string]any{"content": "favourite colour: teal"}})
	if err != nil || res.IsError {
		t.Fatalf("memory_save: %v %+v", err, res)
	}
	if ms, _ := a.Memory.List(ctx, bot.ID, ""); len(ms) == 0 {
		t.Fatal("memory not stored")
	}

	// Another bot's endpoint with this token: refused.
	if _, err := connect("/mcp/bots/" + other.ID); err == nil {
		t.Fatal("token of one bot opened another bot's endpoint")
	}

	// Catalog comes from the gateway (Playwright and friends).
	cat, err := a.API.Connections.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range cat {
		if c.ID == "playwright" && c.Input.Transport == "stdio" && c.Input.Command != nil {
			found = true
		}
	}
	if !found {
		b, _ := json.Marshal(cat)
		t.Fatalf("no playwright template: %s", b)
	}

	// Providers: a custom provider needs a base URL; keys are sealed in the store.
	key := "made-up-openai-key"
	const out = "brain_out:api::anthropic|" // the engine keeps away from this brain
	if err := a.Store.SetSetting(ctx, out, `{"cause":"key"}`); err != nil {
		t.Fatal(err)
	}
	info, err := a.API.Providers.Put(ctx, "anthropic", domain.ProviderInput{APIKey: &key})
	if err != nil || !info.Configured || info.KeyHint == nil || *info.KeyHint != "made-up-…-key" {
		t.Fatalf("put provider: %+v %v", info, err)
	}
	if v, err := a.Store.Setting(ctx, out); err != nil || v != "" {
		t.Fatalf("the engine did not hear of the new key: %q %v", v, err)
	}
	if got, _ := a.Store.ProviderKey(ctx, "anthropic"); got != key {
		t.Fatalf("stored key %q", got)
	}
	if _, err := a.API.Providers.Put(ctx, "my-proxy", domain.ProviderInput{}); err == nil {
		t.Fatal("custom provider without base URL accepted")
	}
	if !a.Engine.CanRun(domain.Brain{Kind: "api", Provider: "anthropic", Model: "x"}) || !a.Engine.CanRun(domain.Brain{Kind: "acp", AgentID: "claude-acp"}) {
		t.Fatal("factories not registered")
	}
}
