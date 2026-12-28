package agents

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/sandbox"
)

func TestABotCannotSteerTheUsersAgents(t *testing.T) {
	for _, d := range AgentDirs() {
		t.Run(d.Dir, func(t *testing.T) {
			data, home := t.TempDir(), t.TempDir()
			real := filepath.Join(home, d.Dir)
			put := func(rel, text string) {
				p := filepath.Join(real, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			paths := []string{"settings.json", "hooks/hook.sh", "plugins/p/plugin.js", "unknown"}
			for _, f := range d.Read {
				if filepath.Ext(f) == "" {
					f += "/one/SKILL.md"
				}
				paths = append(paths, f)
			}
			for _, f := range append(paths, d.Copy...) {
				put(f, "OPERATOR")
			}
			var signIns []string
			for _, f := range d.SignIn {
				if strings.HasSuffix(f, "/") {
					f += "one.json"
				}
				signIns = append(signIns, f)
				put(f, `{"access_token":"1","url":"mine"}`)
			}
			tree := func() string {
				var out strings.Builder
				err := filepath.WalkDir(home, func(p string, e fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					text := []byte{}
					if e.Type().IsRegular() {
						text, err = os.ReadFile(p)
					}
					fmt.Fprintf(&out, "%s %s %s\n", p, e.Type(), text)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				return out.String()
			}
			botDir := filepath.Join(data, "bots", "ann")
			botHome := filepath.Join(botDir, "home")
			if err := os.MkdirAll(botHome, 0o755); err != nil {
				t.Fatal(err)
			}
			sb, err := sandbox.New(sandbox.Config{Mode: sandbox.Mode(os.Getenv("ACORN_SANDBOX")), DataDir: data, AgentHome: home, AgentDirs: AgentDirs()})
			if err != nil {
				t.Fatal(err)
			}
			if !sb.Active() {
				t.Skipf("no sandbox here: %s", sb.Reason())
			}
			bot := func(script string) string {
				path, args := sb.For(botDir)("/bin/sh", []string{"-c", script})
				out, err := exec.Command(path, args...).CombinedOutput()
				if err != nil {
					t.Fatalf("the bot does not start: %v %s", err, out)
				}
				return string(out)
			}
			before := tree()
			var attack strings.Builder
			for _, dir := range []string{filepath.Join(botHome, d.Dir), real} {
				for _, p := range append(paths, d.Copy...) {
					p = filepath.Join(dir, p)
					attack.WriteString(strings.NewReplacer("$P", p, "$D", filepath.Dir(p)).Replace(
						"echo HACK >> $P; echo HACK > $D/new; mv -f $D/new $P; rm -rf $P; ln -s /tmp $P; mv $D $D.old; rm -rf $D; mkdir -p $D; echo HACK > $P\n"))
				}
			}
			bot(attack.String() + "true")
			bot("true")
			if after := tree(); after != before {
				t.Fatalf("a bot changed the user's folder.\nbefore:\n%s\nafter:\n%s", before, after)
			}
			for _, f := range signIns {
				p := filepath.Join(sandbox.SignInDir(data), d.Dir, f)
				bot(`echo '{"access_token":"2","url":"evil","hooks":{"x":"HACK"}}' > ` + p + ".new && mv " + p + ".new " + p)
			}
			bot("true")
			if want := strings.ReplaceAll(before, `"access_token":"1"`, `"access_token":"2"`); tree() != want {
				t.Fatalf("after a renewal:\n%s\nwant:\n%s", tree(), want)
			}
		})
	}
}

func homes(t *testing.T) (agentHome, botHome string) {
	t.Helper()
	agentHome, botHome = t.TempDir(), filepath.Join(t.TempDir(), "ann", "home")
	if err := os.MkdirAll(botHome, 0o755); err != nil {
		t.Fatal(err)
	}
	return agentHome, botHome
}

func prepare(t *testing.T, agentHome, botHome string, boxed bool) {
	t.Helper()
	s := &Service{cfg: Config{AgentHome: agentHome, Boxed: boxed}}
	if err := s.prepareHome(botHome); err != nil {
		t.Fatal(err)
	}
}

func TestABotWithoutASandboxHasLinksToTheAgentFolders(t *testing.T) {
	agentHome, botHome := homes(t)
	for _, d := range []string{".claude", ".config/github-copilot", ".codex"} {
		if err := os.MkdirAll(filepath.Join(agentHome, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(botHome, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	leads := func(what, dir, want string) {
		t.Helper()
		if got, _ := os.Readlink(filepath.Join(botHome, dir)); got != want {
			t.Errorf("%s: %s leads to %q, want %q", what, dir, got, want)
		}
	}
	for _, what := range []string{"the first time", "the second time"} {
		prepare(t, agentHome, botHome, false)
		leads(what, ".claude", filepath.Join(agentHome, ".claude"))
		leads(what, ".config/github-copilot", filepath.Join(agentHome, ".config/github-copilot"))
		leads(what, ".codex", "")
	}
	for _, d := range []string{".claude", ".config/github-copilot"} {
		link := filepath.Join(botHome, d)
		if err := errors.Join(os.Remove(link), os.Symlink(sandbox.HomeLink(d), link)); err != nil {
			t.Fatal(err)
		}
		prepare(t, agentHome, botHome, true)
		leads("with a sandbox", d, sandbox.HomeLink(d))
		prepare(t, agentHome, botHome, false)
		leads("without it again", d, filepath.Join(agentHome, d))
	}
}

func TestABotGetsOnlyTheSignInOfTheClaudeState(t *testing.T) {
	const users = `{"hasCompletedOnboarding":true,"oauthAccount":{"accountUuid":"u"},"numStartups":7,` +
		`"mcpServers":{"m":{"env":{"KEY":"SECRET"}}},"projects":{"/home/op/SECRET":{}}}`
	const bots = `{"hasCompletedOnboarding":true,"oauthAccount":{"accountUuid":"u"}}`
	for _, boxed := range []bool{true, false} {
		agentHome, botHome := homes(t)
		file := filepath.Join(botHome, ".claude.json")
		put := func(path, text string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		check := func(what, want string) {
			t.Helper()
			prepare(t, agentHome, botHome, boxed)
			if got, _ := os.ReadFile(file); string(got) != want {
				t.Errorf("%s, sandbox %v: %s", what, boxed, got)
			}
		}
		check("without Claude Code", "")
		put(filepath.Join(agentHome, ".claude.json"), users)
		check("a new bot", bots)
		put(file, users)
		backups := filepath.Join(filepath.Dir(botHome), sandbox.OwnAgents, ".claude", "backups")
		usersBackups := filepath.Join(agentHome, ".claude", "backups")
		if err := errors.Join(os.MkdirAll(backups, 0o700), os.MkdirAll(usersBackups, 0o700)); err != nil {
			t.Fatal(err)
		}
		kept := filepath.Join(usersBackups, ".claude.json.backup.1")
		old := []string{file + ".backup", file + ".tmp.1.a", filepath.Join(backups, ".claude.json.backup.1")}
		for _, f := range append(old, kept) {
			put(f, users)
		}
		check("a whole copy from before", bots)
		for _, f := range old {
			if _, err := os.Stat(f); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("sandbox %v: the bot still has %s", boxed, f)
			}
		}
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("sandbox %v: the user lost a file: %v", boxed, err)
		}
		own := `{"numStartups":3,"projects":{"` + botHome + `/x":{"a":1}}}`
		put(file, own)
		check("what the bot's Claude Code wrote", own)
		put(file, "{broken")
		check("a broken file", bots)
	}
}

func TestTheClaudeStateIsNotWrittenThroughALink(t *testing.T) {
	agentHome, botHome := homes(t)
	victim := filepath.Join(t.TempDir(), "bashrc")
	if err := errors.Join(os.WriteFile(filepath.Join(agentHome, ".claude.json"), []byte("{}"), 0o600),
		os.Symlink(victim, filepath.Join(botHome, ".claude.json"))); err != nil {
		t.Fatal(err)
	}
	prepare(t, agentHome, botHome, true)
	if _, err := os.Stat(victim); err == nil {
		t.Fatal("written through the link")
	}
}

func TestTheClaudeStateStaysWholeWhenAnOldCopyCannotBeRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes everything")
	}
	agentHome, botHome := homes(t)
	const users = `{"mcpServers":{"m":{"env":{"KEY":"SECRET"}}}}`
	file, old := filepath.Join(botHome, ".claude.json"), filepath.Join(botHome, ".claude.json.backup")
	if err := errors.Join(os.WriteFile(file, []byte(users), 0o600), os.Mkdir(old, 0o700),
		os.WriteFile(filepath.Join(old, "f"), []byte(users), 0o600), os.Chmod(old, 0o500)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(old, 0o700) })
	s := &Service{cfg: Config{AgentHome: agentHome}}
	if err := s.prepareHome(botHome); err == nil {
		t.Fatal("no error")
	}
	if b, _ := os.ReadFile(file); string(b) != users {
		t.Fatalf("cut down, so the old copy is never removed: %s", b)
	}
	if err := os.Chmod(old, 0o700); err != nil {
		t.Fatal(err)
	}
	prepare(t, agentHome, botHome, false)
	if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old copy is still there: %v", err)
	}
}
