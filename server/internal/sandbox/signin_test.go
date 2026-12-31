package sandbox

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	sharedOld = `{"claudeAiOauth":{"accessToken":"old","refreshToken":"old"}}`
	sharedNew = `{"claudeAiOauth":{"accessToken":"new","refreshToken":"new"}}`
)

func TestBotsDoNotSeeTheUsersMCPServers(t *testing.T) {
	b := agentBox(t, func(c *Config) {
		write(t, filepath.Join(c.AgentHome, ".claude", ".credentials.json"), `{"claudeAiOauth":{"accessToken":"mine"},"mcpOAuth":{"m":{"accessToken":"SECRET-mcp"}},"mcpOAuthClientConfig":{"m":{"clientSecret":"SECRET-client"}},"pluginSecrets":{"p":{"token":"SECRET-plugin"}}}`)
		write(t, filepath.Join(SignInDir(c.DataDir), ".codex", ".credentials.json"), "SECRET-codex-mcp")
		symlink(t, filepath.Join(SignInDir(c.DataDir), ".codex", ".credentials.json"), filepath.Join(c.DataDir, "bots", "ann", "agent-private", ".codex", ".credentials.json"))
		closed := filepath.Dir(write(t, filepath.Join(SignInDir(c.DataDir), ".gone", "auth.json"), "SECRET-closed"))
		if err := os.Chmod(closed, 0); err != nil {
			t.Fatal(err)
		}
	})
	b.works("the sign-in", "cat ~/.claude/.credentials.json", "mine")
	closed := filepath.Join(SignInDir(b.data), ".gone")
	if err := os.Chmod(closed, 0o700); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(closed, "auth.json")) {
		t.Error("a closed folder still has a file that is not shared")
	}
	if out, _ := b.run("cat ~/.claude/.credentials.json; grep -r SECRET " + SignInDir(b.data)); strings.Contains(out, "SECRET") {
		t.Errorf("a bot reads %s", out)
	}
	b.works("its own file", "echo mine > ~/.codex/.credentials.json", "")
	if exists(filepath.Join(SignInDir(b.data), ".codex", ".credentials.json")) {
		t.Error("the other bots get the bot's own sign-ins to MCP servers")
	}
	b.works("renew", `f=$(readlink ~/.claude/.credentials.json); text=$(sed s/mine/renewed/ "$f") && echo "$text" > "$f"`, "")
	b.sync()
	if got := b.file(".claude/.credentials.json"); !strings.Contains(got, "renewed") || strings.Count(got, "SECRET") != 3 {
		t.Errorf("the user's file: %s", got)
	}
}

func TestABotCannotCloseTheSignIns(t *testing.T) {
	for what, script := range map[string]string{
		"the folder":           "chmod 000 STORE",
		"a folder in it":       "chmod 000 STORE/.claude",
		"only for writing":     "chmod 500 STORE/.claude STORE",
		"the file":             "chmod 000 STORE/.claude/.credentials.json",
		"a closed folder more": "rm STORE/.claude/.credentials.json; mkdir -p STORE/.claude/.credentials.json/x/y; chmod 000 STORE/.claude/.credentials.json/x",
	} {
		t.Run(what, func(t *testing.T) {
			b := agentBox(t, nil)
			b.works("start", "true", "")
			b.works("the attack", strings.ReplaceAll(script, "STORE", SignInDir(b.data)), "")
			b.sync()
			b.works("the sign-in after that", "cat ~/.claude/.credentials.json && touch "+SignInDir(b.data)+"/.claude/x", sharedOld)
		})
	}
}

func TestARenewedSignInWaitsUntilItCanBeStored(t *testing.T) {
	b := agentBox(t, nil)
	b.works("over the link", `echo '{"accessToken":"cursor-new"}' > ~/.config/cursor/t && mv ~/.config/cursor/t ~/.config/cursor/auth.json`, "")
	closed := filepath.Join(SignInDir(b.data), ".config", "cursor")
	if err := os.Chmod(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	b.sb.signIns.adoptAll()
	if got, _ := os.ReadFile(filepath.Join(b.dir, "agent-private", ".config", "cursor", "auth.json")); !strings.Contains(string(got), "cursor-new") {
		t.Fatalf("the bot's file is now %q", got)
	}
	b.sync()
	b.sync()
	if got := b.file(".config/cursor/auth.json"); !strings.Contains(got, "cursor-new") {
		t.Errorf("the user's file: %q", got)
	}
}

func TestALastingFaultIsLoggedOnce(t *testing.T) {
	var log bytes.Buffer
	b := agentBox(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(&log, nil)) })
	real := filepath.Join(b.host, ".codex", "auth.json")
	for want := 1; want <= 2; want++ {
		if err := os.Chmod(real, 0); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			b.sb.signIns.pass()
		}
		if got := strings.Count(log.String(), "file=.codex/auth.json"); got != want {
			t.Fatalf("%d warnings, want %d:\n%s", got, want, &log)
		}
		if err := os.Chmod(real, 0o600); err != nil {
			t.Fatal(err)
		}
		b.sb.signIns.pass()
	}
}

func TestASignInThatCannotBeStoredIsLoggedOnce(t *testing.T) {
	var log bytes.Buffer
	b := agentBox(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(&log, nil)) })
	b.sb.signIns.pass()
	later(t, write(t, filepath.Join(SignInDir(b.data), ".codex", "auth.json"), "codex-renewed"))
	real := filepath.Join(b.host, ".codex")
	if err := os.Chmod(real, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(real, 0o700) })
	for range 3 {
		b.sb.signIns.pass()
	}
	if got := strings.Count(log.String(), "file=.codex/auth.json"); got != 1 {
		t.Errorf("%d warnings:\n%s", got, &log)
	}
	if err := os.Chmod(real, 0o700); err != nil {
		t.Fatal(err)
	}
	b.sb.signIns.pass()
	if got := b.file(".codex/auth.json"); got != "codex-renewed" {
		t.Errorf("the user's file: %q", got)
	}
}

func TestSignInsAreInStepWhileTheServerRuns(t *testing.T) {
	b := agentBox(t, nil)
	real, shared := filepath.Join(b.host, ".claude", ".refresh.lock"), filepath.Join(SignInDir(b.data), ".claude", ".refresh.lock")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	b.sb.signIns.pass()
	if !exists(shared) {
		t.Fatal("no lock for the bots")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b.sb.RunSignIns(ctx)
	if got, _ := os.ReadFile(filepath.Join(SignInDir(b.data), ".claude", ".credentials.json")); string(got) != sharedOld {
		t.Errorf("the bots have %q", got)
	}
	if exists(shared) || !exists(real) {
		t.Errorf("after the end: the lock of the server %v, the one of the user %v", exists(shared), exists(real))
	}
}

type onLog struct {
	slog.Handler
	do func(message string)
}

func (h onLog) Handle(_ context.Context, r slog.Record) error { h.do(r.Message); return nil }

func (h onLog) Enabled(context.Context, slog.Level) bool { return true }

func TestTheLockGoesOnlyAfterTheRenewedSignInIsThere(t *testing.T) {
	b := agentBox(t, nil)
	s := b.sb.signIns
	real, shared := filepath.Join(b.host, ".claude", ".refresh.lock"), filepath.Join(SignInDir(b.data), ".claude", ".refresh.lock")
	s.pass()
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	s.pass()
	write(t, filepath.Join(SignInDir(b.data), ".claude", ".credentials.json"), sharedNew)
	if err := os.Remove(shared); err != nil {
		t.Fatal(err)
	}
	renewed := false
	s.log = slog.New(onLog{slog.DiscardHandler, func(message string) {
		if strings.Contains(message, "renewed a sign-in") {
			renewed = true
			if !exists(real) {
				t.Error("the user's program could read the spent sign-in: its lock went first")
			}
		}
	}})
	s.pass()
	if !renewed || exists(real) || !strings.Contains(b.file(".claude/.credentials.json"), "new") {
		t.Errorf("renewed %v, lock left %v", renewed, exists(real))
	}
}
