package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/sandbox"
	"acorn/internal/sites"
	"acorn/internal/store"
)

// What a routine watches for a bot has the limits of the bot: the websites its
// user chose, for a page and for a command, and the memory of all its programs.
func TestAWatchKeepsToTheLimitsOfItsBot(t *testing.T) {
	t.Parallel()
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Full: true, AgentHome: t.TempDir(), RegistryURL: "-", SandboxMode: sandbox.ModeAuto})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	bot, err := a.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "x"},
		Permissions: &domain.BotPermissions{Shell: true, Network: true, Internet: domain.InternetSites, Sites: []string{"allowed.example"}}})
	if err != nil {
		t.Fatal(err)
	}

	page := httptest.NewServer(http.NotFoundHandler())
	defer page.Close()
	var blocked *sites.BlockedError
	if res, err := (watchEnv{a}).WebClient(bot.ID, page.Client()).Get(page.URL); !errors.As(err, &blocked) {
		t.Errorf("a page that is not on the list: %v %v", res, err)
	}

	sh, err := a.Engine.Shell(bot)
	if err != nil {
		t.Fatal(err)
	}
	cmd := sh.Command(t.Context(), "/bin/sh", "true")
	st, err := a.BotLimits.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Usage[bot.ID]; !ok {
		t.Error("nothing counts the memory of the command")
	}
	// Bubblewrap says it in its arguments. A machine without it has no such limit.
	if a.Sandbox.Kind() == sandbox.ModeBwrap && a.Sandbox.CanLimitNet() && !slices.Contains(cmd.Args, "--unshare-net") {
		t.Errorf("the command has the whole network: %q", cmd.Args)
	}
}
