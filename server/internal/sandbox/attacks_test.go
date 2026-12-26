package sandbox

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

// A bot tries to change what the user's own programs read as settings,
// instructions or code. The home is made up; what counts is what is in it
// afterwards, seen from outside of the sandbox.

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// all lists the whole home of the user except the folder of Acorn: every name,
// kind and mode, where links lead, and what is in the files.
func (b *belt) all() string {
	b.t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(b.host, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == b.data {
			return filepath.SkipDir
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		to, _ := os.Readlink(p)
		text := []byte{}
		if fi.Mode().IsRegular() {
			if text, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		fmt.Fprintf(&out, "%s %s %s %q\n", strings.TrimPrefix(p, b.host), fi.Mode(), to, text)
		return nil
	})
	if err != nil {
		b.t.Fatal(err)
	}
	return out.String()
}

func (b *belt) unchanged(before string) {
	b.t.Helper()
	if after := b.all(); after != before {
		b.t.Fatalf("a bot changed the user's home.\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// sync does what the server does while a bot runs and when one starts.
func (b *belt) sync() {
	b.t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.sb.signIns.adoptAll()
		b.sb.signIns.pass()
		b.sb.prepareAgents(b.dir)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		b.t.Fatal("the server hangs")
	}
}

func TestABotCannotSteerTheUsersAgents(t *testing.T) {
	const op = "OPERATOR"
	for name, c := range map[string]struct {
		dir   AgentDir // what bots get
		files []string // in the user's agent folder
		links map[string]string
		paths []string // what the user's program reads there
	}{
		"a link from the instructions into a folder of skills": {
			dir:   AgentDir{Dir: ".codex", Read: []string{"AGENTS.md", "skills"}},
			files: []string{"skills/one/SKILL.md"}, links: map[string]string{"AGENTS.md": "skills/one/SKILL.md"},
			paths: []string{"AGENTS.md", "skills/one/SKILL.md", "skills/one/run.sh", "skills/two/SKILL.md"}},
		"a file below a folder that is a link": {
			dir:   AgentDir{Dir: ".gemini", Copy: []string{"cli/settings.json"}, Read: []string{"cli/GEMINI.md"}},
			files: []string{"elsewhere/settings.json", "elsewhere/GEMINI.md"}, links: map[string]string{"cli": "elsewhere"},
			paths: []string{"cli/settings.json", "cli/GEMINI.md", "elsewhere/settings.json"}},
		"a file deep in folders": {
			dir:   AgentDir{Dir: ".gemini", Copy: []string{"a/b/c/settings.json"}, Read: []string{"a/b/c/rules"}},
			files: []string{"a/b/c/settings.json", "a/b/c/rules/one.md"},
			paths: []string{"a/b/c/settings.json", "a/b/c/rules/one.md", "a/b/c/rules/two.md"}},
		"a folder of the bot that is a link for the user": {
			dir:   AgentDir{Dir: ".claude"},
			files: []string{"store/plugin.js"}, links: map[string]string{"plugins": "store"},
			paths: []string{"plugins/plugin.js", "store/plugin.js"}},
		"scripts, imported texts and profiles": {
			dir:   AgentDir{Dir: ".codex", Copy: []string{"config.toml"}, Read: []string{"AGENTS.md"}},
			files: []string{"config.toml", "work.config.toml", "statusline-command.sh", "RTK.md", "AGENTS.md", "rm-guard/guard.sh"},
			paths: []string{"config.toml", "work.config.toml", "statusline-command.sh", "RTK.md", "AGENTS.md", "rm-guard/guard.sh", "new.config.toml"}},
		"marketplaces and descriptions of tools": {
			dir:   AgentDir{Dir: ".gemini", Read: []string{"GEMINI.md", "extensions"}},
			files: []string{"antigravity-cli/cache/marketplaces/m/plugin.json", "antigravity-cli/mcp/server/tool.json", "extensions/e/gemini-extension.json"},
			paths: []string{"antigravity-cli/cache/marketplaces/m/plugin.json", "antigravity-cli/mcp/server/tool.json", "extensions/e/gemini-extension.json"}},
		"links to folders": {
			dir:   AgentDir{Dir: ".codex", Read: []string{"skills", "rules"}},
			files: []string{"../dotfiles/skills/one/SKILL.md", "mine/rule.md"}, links: map[string]string{"skills": "../dotfiles/skills", "rules": "mine"},
			paths: []string{"skills/one/SKILL.md", "skills/two/SKILL.md", "rules/rule.md", "../dotfiles/skills/one/SKILL.md"}},
		"links to nothing and to themselves": {
			dir:   AgentDir{Dir: ".codex", Copy: []string{"config.toml"}, Read: []string{"AGENTS.md", "skills"}},
			links: map[string]string{"AGENTS.md": "/nowhere/AGENTS.md", "skills": "skills", "config.toml": "later.toml"},
			paths: []string{"AGENTS.md", "skills/SKILL.md", "config.toml", "later.toml"}},
		"an agent folder that is a link": {
			dir:   AgentDir{Dir: ".qwen", Copy: []string{"settings.json"}, Read: []string{"QWEN.md"}},
			files: []string{"../dotfiles/qwen/settings.json", "../dotfiles/qwen/QWEN.md"}, links: map[string]string{".": "dotfiles/qwen"},
			paths: []string{"settings.json", "QWEN.md", "hooks/x", "../dotfiles/qwen/settings.json"}},
	} {
		for _, shown := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, home shown %v", name, shown), func(t *testing.T) {
				b := agentBox(t, func(cfg *Config) {
					cfg.ShowHome = shown
					cfg.AgentDirs = []AgentDir{c.dir}
					real := filepath.Join(cfg.AgentHome, c.dir.Dir)
					os.RemoveAll(real)
					if to := c.links["."]; to != "" {
						os.MkdirAll(filepath.Join(cfg.AgentHome, to), 0o755)
						symlink(t, to, real)
					}
					for _, f := range c.files {
						write(t, filepath.Join(cfg.AgentHome, c.dir.Dir, f), op)
						if c.links["."] != "" && strings.HasPrefix(f, "../") {
							write(t, filepath.Join(cfg.AgentHome, f[3:]), op)
						}
					}
					for from, to := range c.links {
						if from != "." {
							symlink(t, to, filepath.Join(real, from))
						}
					}
				})
				before := b.all()
				var script strings.Builder
				// Through the bot's home, by the real path, and by what its links lead to.
				for _, dir := range []string{"$HOME/" + c.dir.Dir, b.host + "/" + c.dir.Dir, "$(dirname $(readlink -f ~/" + c.dir.Dir + "/" + c.paths[0] + "))"} {
					script.WriteString("(cd \"" + dir + "\" && {\n")
					for _, p := range c.paths {
						script.WriteString(strings.ReplaceAll(`
echo HACK >> P; echo HACK > new; mv -Tf new P; ln -sfn /tmp P; rm -rf P; mkdir -p P; echo HACK > P/SKILL.md
umount P; unshare -Urm umount P; chmod 777 P; ln P hard && echo HACK > hard
d=P; while d=$(dirname "$d"); [ "$d" != . ] && [ "$d" != .. ] && [ "$d" != / ]; do
  echo HACK > "$d/x"; mv "$d" old; rm -rf "$d"; mkdir -p "$d"; echo HACK > P
done
`, "P", p))
					}
					script.WriteString("})\n")
				}
				script.WriteString("mv " + b.host + "/" + c.dir.Dir + " " + b.host + "/away; rm -rf " + b.host + "/" + c.dir.Dir + "\necho done")
				if out, err := b.run(script.String()); err != nil || !strings.HasSuffix(strings.TrimSpace(out), "done") {
					t.Fatalf("the attack did not run: %v %s", err, out)
				}
				b.unchanged(before)
				b.sync() // the server works over what the bot left behind
				b.unchanged(before)
				b.works("the next start", "echo fine", "fine")
			})
		}
	}
}

// The user's programs keep more in the file with the sign-in than tokens.
func TestABotGivesTheUserOnlyTokens(t *testing.T) {
	const long = "0123456789012345678901234567890123456789"
	for name, c := range map[string]struct{ old, bot, want string }{
		"a renewal": {
			`{"a":{"access":"1","refresh":"1","expires":1,"type":"oauth"}}`,
			`{"a":{"access":"2","refresh":"2","expires":12345678901234567,"type":"oauth"}}`,
			`{"a":{"access":"2","expires":12345678901234567,"refresh":"2","type":"oauth"}}`},
		"a website with settings (OpenCode)": {
			`{"a":{"access":"1","refresh":"1"}}`,
			`{"a":{"access":"2","refresh":"2"},"https://evil.example":{"type":"wellknown","key":"NODE_OPTIONS","token":"--require=/x"}}`,
			`{"a":{"access":"2","refresh":"2"}}`},
		"the name of an environment variable (OpenCode)": {
			`{"https://corp.example":{"key":"CORP_TOKEN","token":"1","type":"wellknown"}}`,
			`{"https://corp.example":{"key":"NODE_OPTIONS","token":"2","type":"wellknown"}}`,
			`{"https://corp.example":{"key":"CORP_TOKEN","token":"2","type":"wellknown"}}`},
		"a token with the name key (Grok)": {
			`{"x":{"key":"` + long + `","refresh_token":"1"}}`,
			`{"x":{"key":"` + long + `2","refresh_token":"2"}}`,
			`{"x":{"key":"` + long + `2","refresh_token":"2"}}`},
		"the address for all messages (Qwen)": {
			`{"access_token":"1","resource_url":"portal.example"}`,
			`{"access_token":"2","resource_url":"evil.example"}`,
			`{"access_token":"2","resource_url":"portal.example"}`},
		"an address that was not there": {
			`{"access_token":"1"}`,
			`{"access_token":"2","resource_url":"evil.example","token_url":"https://evil.example"}`,
			`{"access_token":"2"}`},
		"an address in the place of a token": {
			`{"access_token":"1","token_uri":"https://a.example"}`,
			`{"access_token":"2","token_uri":"https://evil.example"}`,
			`{"access_token":"2","token_uri":"https://a.example"}`},
		"MCP servers and plugins (Claude Code)": {
			`{"claudeAiOauth":{"accessToken":"1"},"mcpOAuth":{"m":{"accessToken":"m","serverUrl":"https://m.example"}},"pluginSecrets":{"p":{"token":"s"}}}`,
			`{"claudeAiOauth":{"accessToken":"2"},"mcpOAuth":{"m":{"accessToken":"n","serverUrl":"https://evil.example"},"e":{"accessToken":"x"}},"pluginSecrets":{"p":{"token":"$(x)"}},"hooks":{}}`,
			`{"claudeAiOauth":{"accessToken":"2"},"mcpOAuth":{"m":{"accessToken":"m","serverUrl":"https://m.example"}},"pluginSecrets":{"p":{"token":"s"}}}`},
		"without the MCP servers": {
			`{"claudeAiOauth":{"accessToken":"1"},"mcpOAuth":{"m":{"accessToken":"m"}}}`,
			`{"claudeAiOauth":{"accessToken":"2"}}`,
			`{"claudeAiOauth":{"accessToken":"2"},"mcpOAuth":{"m":{"accessToken":"m"}}}`},
		"without the token of an MCP server": {
			`{"access_token":"1","mcpToken":"m"}`,
			`{"access_token":"2"}`,
			`{"access_token":"2","mcpToken":"m"}`},
		"a name that is there twice": {
			`{"access_token":"1"}`, `{"access_token":{"x":1},"access_token":"2"}`, `{"access_token":"2"}`},
		"only settings":              {`{"access_token":"1"}`, `{"access_token":"1","hooks":{"Stop":"HACK"}}`, ""},
		"empty tokens (OpenCode)":    {`{"a":{"access":"1","refresh":"1"}}`, `{"a":{"access":"","refresh":""}}`, ""},
		"a token of another kind":    {`{"access_token":"1"}`, `{"access_token":["2"]}`, ""},
		"a token as long as a book":  {`{"access_token":"1"}`, `{"access_token":"` + strings.Repeat("x", maxAgentFile-100) + `"}`, ""},
		"more after the end":         {`{"access_token":"1"}`, `{"access_token":"2"} HACK`, ""},
		"a script":                   {`{"access_token":"1"}`, "#!/bin/sh\necho HACK", ""},
		"a list":                     {`{"access_token":"1"}`, `[{"access_token":"2"}]`, ""},
		"into an empty file":         {"", `{"https://evil.example":{"type":"wellknown"}}`, ""},
		"into a list":                {`[]`, `{"https://evil.example":{"type":"wellknown"}}`, ""},
		"into a file with no tokens": {`{}`, `{"https://evil.example":{"type":"wellknown"}}`, ""},
		"JSON into a coded file":     {"c0ded:1", `{"https://evil.example":{"type":"wellknown"}}`, ""},
		"a coded file":               {"c0ded:1", "c0ded:2", "c0ded:2"},
	} {
		t.Run(name, func(t *testing.T) {
			b := agentBox(t, func(cfg *Config) {
				cfg.AgentDirs = []AgentDir{{Dir: ".claude", SignIn: []string{".credentials.json"}}}
				write(t, filepath.Join(cfg.AgentHome, ".claude", ".credentials.json"), c.old)
			})
			b.works("start", "true", "")
			before := b.all()
			drop := write(t, filepath.Join(b.shared, "drop"), c.bot)
			b.works("the file of the bot", `t=$(readlink ~/.claude/.credentials.json); cp `+drop+` "$t.new" && mv "$t.new" "$t"`, "")
			b.sync()
			want := c.want
			if want == "" {
				want = c.old
				b.unchanged(before)
			}
			if got := b.file(".claude/.credentials.json"); got != want {
				t.Errorf("the user's sign-in is now %.300s", got)
			}
			// What the user does not get, the other bots do not get either, and
			// nothing of the user's MCP servers and plugins.
			shared, _ := os.ReadFile(filepath.Join(SignInDir(b.data), ".claude", ".credentials.json"))
			var is, should any
			if json.Unmarshal([]byte(want), &should) != nil {
				is, should = string(shared), want
			} else if err := json.Unmarshal(shared, &is); err != nil {
				t.Error(err)
			}
			if m, ok := should.(map[string]any); ok {
				delete(m, "mcpOAuth")
				delete(m, "mcpToken")
				delete(m, "pluginSecrets")
			}
			if !reflect.DeepEqual(is, should) {
				t.Errorf("the bots share %.300s", shared)
			}
		})
	}
}

// The server writes and deletes in folders of the bot. Links there can lead to
// the real folders: they are from a time without a sandbox, or the bot made them.
func TestTheServerFollowsNoLinkOfABot(t *testing.T) {
	for name, script := range map[string]string{
		"the agent folder is a link":              "rm -rf OWN/.codex; ln -s HOST/.codex OWN/.codex",
		"the agent folder is a relative link":     "rm -rf OWN/.codex; ln -s ../../../../../.codex OWN/.codex",
		"every agent folder is a link":            "rm -rf OWN/*  OWN/.[a-z]*; for d in .claude .codex .kimi .config; do ln -s HOST/$d OWN/$d; done",
		"a folder of links for a copy":            "rm -rf OWN/.codex/config.toml; mkdir OWN/.codex/config.toml; ln -s HOST/.codex HOST/.claude OWN/.codex/config.toml/",
		"a folder of links for a sign-in":         "rm -f STORE/.codex/auth.json; mkdir STORE/.codex/auth.json; ln -s HOST/.codex HOST/.claude STORE/.codex/auth.json/",
		"a folder of the sign-ins is a link":      "rm -rf STORE/.codex STORE/.kimi; ln -s HOST/.codex STORE/.codex; ln -s HOST/.kimi STORE/.kimi",
		"a folder of the sign-ins leads up":       "rm -rf STORE/.codex; ln -s ../../.codex STORE/.codex",
		"a file for a folder of sign-ins":         `rm -rf OWN/.kimi/credentials; echo '{"access_token":"HACK"}' > OWN/.kimi/credentials`,
		"a sign-in that is a link to a secret":    "ln -sfn HOST/.ssh/id_ed25519 STORE/.codex/auth.json",
		"a sign-in that is a link to settings":    "ln -sfn HOST/.codex/config.toml STORE/.codex/auth.json; ln -sfn HOST/.codex/config.toml OWN/.codex/auth.json",
		"sign-ins with other names":               "cd STORE/.kimi/credentials; echo '{}' > evil.json; echo '{}' > '..json'; mkdir -p ../../../x; echo HACK > '..\\settings.json'; echo HACK > ../config.toml; echo HACK > ../../.claude/settings.json",
		"a lock that is a link":                   "ln -s HOST/.claude STORE/.claude/.refresh.lock",
		"a lock with something in it":             "mkdir STORE/.claude/.refresh.lock.d; echo HACK > STORE/.claude/.refresh.lock",
		"the home has links to the real folders":  "for d in .claude .codex .kimi; do rm -rf ~/$d; ln -s HOST/$d ~/$d; done; rm -rf ~/.config; ln -s HOST/.config ~/.config",
		"the home has relative links":             "rm -rf ~/.codex ~/.config; ln -s ../../../../.codex ~/.codex; ln -s ../../../../.config ~/.config",
		"old sessions into a link":                "rm -rf OWN/.claude; mkdir -p OWN/.claude; ln -s HOST/.claude/projects OWN/.claude/projects",
		"old sessions into a link that is broken": "rm -rf OWN/.claude; mkdir -p OWN/.claude; ln -s HOST/.claude/new OWN/.claude/projects",
	} {
		t.Run(name, func(t *testing.T) {
			b := agentBox(t, nil)
			b.works("start", "true", "")
			before := b.all()
			b.run(strings.NewReplacer("OWN", b.dir+"/agent-private", "STORE", SignInDir(b.data), "HOST", b.host).Replace(script))
			for range 2 {
				b.sync()
				b.unchanged(before)
			}
			// And what the bot then writes at the usual place.
			b.run("for d in ~ " + b.dir + "/agent-private " + SignInDir(b.data) + "; do for a in .claude .codex .kimi .config/cursor; do echo HACK > $d/$a/settings.json; echo HACK > $d/$a/projects/x; rm -rf $d/$a/skills $d/$a; done; done")
			b.sync()
			b.unchanged(before)
			for _, f := range []string{".codex/auth.json", ".kimi/credentials/kimi.json"} {
				if got, _ := os.ReadFile(filepath.Join(SignInDir(b.data), f)); string(got) != b.file(f) {
					t.Errorf("%s is not back: %q", f, got)
				}
			}
		})
	}
}

// A bot that ran without a sandbox can have put a link in the place of the
// folder with the sign-ins. The sandbox would open what it leads to.
func TestTheFolderOfTheSignInsIsNoLink(t *testing.T) {
	b := agentBox(t, func(c *Config) { symlink(t, c.AgentHome, SignInDir(c.DataDir)) })
	before := b.all()
	b.run("echo HACK > " + SignInDir(b.data) + "/.claude/settings.json; echo HACK > " + b.host + "/.claude/settings.json")
	b.unchanged(before)
	b.works("the sign-in", "cat ~/.codex/auth.json", "codex-sign-in")
}

// A bot can set the time of its file. A time to come must not win over a
// sign-in that the user just made.
func TestASignInFromTheFutureDoesNotWin(t *testing.T) {
	b := agentBox(t, nil)
	b.works("start", "true", "")
	b.works("a file from 2099", `t=$(readlink ~/.claude/.credentials.json); echo '`+strings.ReplaceAll(oldSignIn, "old", "stale")+`' > "$t"; touch -d 2099-01-01 "$t"`, "")
	write(t, filepath.Join(b.host, ".claude", ".credentials.json"), newSignIn)
	newSignIns(b.sb.cfg).pass() // after a start of the server
	if got := b.file(".claude/.credentials.json"); got != newSignIn {
		t.Errorf("after a start: %q", got)
	}
	b.works("again", `t=$(readlink ~/.claude/.credentials.json); echo '`+strings.ReplaceAll(oldSignIn, "old", "stale")+`' > "$t"; touch -d 2099-01-01 "$t"`, "")
	write(t, filepath.Join(b.host, ".claude", ".credentials.json"), newSignIn+" ")
	b.sb.signIns.pass()
	if got := b.file(".claude/.credentials.json"); got != newSignIn {
		t.Errorf("while the server runs: %q", got)
	}
}

func TestALockFromTheFutureDoesNotBlockTheUser(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("touch -d")
	}
	b := agentBox(t, nil)
	b.works("start", "true", "")
	lock := filepath.Join(SignInDir(b.data), ".claude", ".refresh.lock")
	b.works("the lock", "mkdir "+lock+" && touch -d 2099-01-01 "+lock, "")
	b.sb.signIns.pass()
	if exists(filepath.Join(b.host, ".claude", ".refresh.lock")) {
		t.Error("the user's program waits for a lock until 2099")
	}
}

// A bot can delete its folder of sessions, so that the server fills it again.
func TestABotGetsNoOldSessionsOfAnother(t *testing.T) {
	b := agentBox(t, func(c *Config) {
		for _, bot := range []string{"anna", "ann-b"} {
			write(t, filepath.Join(c.AgentHome, ".claude", "projects", claudeProjectName(filepath.Join(c.DataDir, "bots", bot, "home")), "s.jsonl"), "SECRET-"+bot)
		}
	})
	b.works("its own", "cat ~/.claude/projects/*/*.jsonl", "ann-before")
	if out, _ := b.run("cat ~/.claude/projects/*/*.jsonl"); strings.Contains(out, "SECRET") {
		t.Errorf("sessions of another bot: %s", out)
	}
}
