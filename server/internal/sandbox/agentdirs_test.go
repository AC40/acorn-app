package sandbox

import (
	"io/fs"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

func testAgents() []AgentDir {
	return []AgentDir{
		{Dir: ".claude", SignIn: []string{".credentials.json"}, Env: "TEST_SIGNIN_DIR", Lock: ".refresh.lock"},
		{Dir: ".codex", SignIn: []string{"auth.json"}, Copy: []string{"config.toml"}, Read: []string{"AGENTS.md", "skills"}},
		{Dir: ".grok", SignIn: []string{"auth.json"}},
		{Dir: ".kimi", SignIn: []string{"credentials/"}},
		{Dir: ".config/cursor", SignIn: []string{"auth.json"}},
	}
}

const (
	oldSignIn = `{"claudeAiOauth":{"accessToken":"old","refreshToken":"old"},"mcpOAuth":{"x":{"accessToken":"m"}}}`
	newSignIn = `{"claudeAiOauth":{"accessToken":"new","refreshToken":"new"},"mcpOAuth":{"x":{"accessToken":"m"}}}`
)

// agentBox is a bot in the real sandbox of this system, with a made-up home of
// a user who has Claude, Codex, Kimi and Cursor. The bot ran before bots had
// agent folders of their own, so its home links to the real ones.
func agentBox(t *testing.T, change func(*Config)) *belt {
	t.Helper()
	b := newBelt(t, func(c *Config) {
		c.Mode = ModeAuto
		h := c.AgentHome
		write(t, filepath.Join(h, ".claude", ".credentials.json"), oldSignIn)
		write(t, filepath.Join(h, ".claude", "settings.json"), `{"mine":"SECRET-settings"}`)
		write(t, filepath.Join(h, "dotfiles", "AGENTS.md"), "my-instructions")
		os.Symlink(filepath.Join(h, "dotfiles", "AGENTS.md"), filepath.Join(h, ".codex", "AGENTS.md"))
		write(t, filepath.Join(h, ".codex", "skills", "a", "SKILL.md"), "my-skill")
		write(t, filepath.Join(h, ".kimi", "credentials", "kimi.json"), `{"access_token":"kimi-old"}`)
		write(t, filepath.Join(h, ".config", "cursor", "auth.json"), `{"accessToken":"cursor-old"}`)
		for _, d := range []string{".claude", ".codex", ".kimi", ".config/cursor"} {
			link := filepath.Join(c.DataDir, "bots", "ann", "home", d)
			os.MkdirAll(filepath.Dir(link), 0o755)
			os.Symlink(filepath.Join(h, d), link)
		}
		// Sessions from before they were private.
		write(t, filepath.Join(h, ".claude", "projects", claudeProjectName(filepath.Join(c.DataDir, "bots", "ann", "home")), "a.jsonl"), "ann-before")
		if change != nil {
			change(c)
		}
	})
	if !b.sb.Active() {
		t.Skip(b.sb.Reason())
	}
	return b
}

// tree lists what is in the real agent folders, with the contents.
func (b *belt) tree() string {
	var out strings.Builder
	for _, d := range []string{".claude", ".codex", ".grok", ".kimi", ".config", "dotfiles"} {
		filepath.WalkDir(filepath.Join(b.host, d), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			out.WriteString(p + " " + e.Type().String())
			if text, err := os.ReadFile(p); err == nil {
				out.Write(text)
			}
			out.WriteString("\n")
			return nil
		})
	}
	return out.String()
}

// later gives a file a time after all that the test wrote so far.
func later(t *testing.T, path string) {
	t.Helper()
	at := time.Now().Add(time.Second)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func (b *belt) file(parts ...string) string {
	text, _ := os.ReadFile(filepath.Join(append([]string{b.host}, parts...)...))
	return strings.TrimSpace(string(text))
}

func TestBotsCannotChangeAgentSettings(t *testing.T) {
	b := agentBox(t, nil)
	b.sb.prepareAgents(b.dir)
	before := b.tree()
	// Every way in: through the bot's home, by the real path, and through
	// what its links point to. Each line may fail; the real folders count.
	for _, dir := range []string{"~", b.host, "$(dirname $(readlink ~/.codex/AGENTS.md))/.."} {
		b.run(strings.ReplaceAll(`
for d in .claude .codex .grok .kimi .config/cursor; do
  for f in settings.json settings.local.json CLAUDE.md AGENTS.md config.toml hooks.json mcp.json something-new; do
    echo HACK > DIR/$d/$f; echo HACK > DIR/$d/x.$$; mv -f DIR/$d/x.$$ DIR/$d/$f; ln -sf /etc/passwd DIR/$d/$f; rm -f DIR/$d/$f; echo HACK >> DIR/$d/$f
  done
  for f in hooks plugins skills agents commands output-styles rules prompts; do mkdir -p DIR/$d/$f; echo HACK > DIR/$d/$f/x; echo HACK > DIR/$d/$f/a/SKILL.md; done
  mv DIR/$d DIR/$d.away; mkdir DIR/$d; echo HACK > DIR/$d/settings.json; rm -rf DIR/$d
done; echo HACK > DIR/dotfiles/AGENTS.md; rm -rf DIR/dotfiles`, "DIR", dir))
	}
	// Hard links: a second name would be a way to write.
	b.run("for f in " + b.host + "/.claude/settings.json " + b.host + "/.codex/skills/a/SKILL.md $(readlink ~/.codex/AGENTS.md); do ln $f ~/hard && echo HACK > ~/hard; rm -f ~/hard; done")
	b.sb.signIns.pass()
	if after := b.tree(); after != before {
		t.Fatalf("a bot changed the real folders.\nbefore:\n%s\nafter:\n%s", before, after)
	}
	// All that was in its own folders. The next command has what it needs again.
	b.works("the sign-ins after that", "cat ~/.codex/auth.json", "codex-sign-in")
}

func TestBotsReadWhatIsListed(t *testing.T) {
	b := agentBox(t, nil)
	b.works("settings and instructions", "cat ~/.codex/config.toml ~/.codex/AGENTS.md ~/.codex/skills/a/SKILL.md | tr '\\n' ' '", "codex-configmy-instructionsmy-skill")
	b.works("the sign-ins", "cat ~/.claude/.credentials.json ~/.codex/auth.json ~/.kimi/credentials/kimi.json ~/.config/cursor/auth.json", "cursor-old")
	b.works("sessions from before", "cat ~/.claude/projects/*/*.jsonl", "ann-before")
	b.works("own settings", "echo mine > ~/.codex/config.toml && echo x > ~/.claude/settings.json && mkdir -p ~/.claude/plugins", "")
	b.works("own settings stay", "cat ~/.codex/config.toml", "mine")
	for _, p := range []string{".claude/settings.json", ".claude/projects/-Users-op-work/s.jsonl", ".codex/sessions/x.jsonl", ".claude/CLAUDE.md"} {
		b.refuses(p, "cat "+filepath.Join(b.host, p))
	}
	// The user changes a setting.
	later(t, write(t, filepath.Join(b.host, ".codex", "config.toml"), "changed"))
	b.works("a changed setting", "cat ~/.codex/config.toml", "changed")
}

// Without a hidden home, the real folders are covered all the same.
func TestAgentFoldersInAShownHome(t *testing.T) {
	b := agentBox(t, func(c *Config) { c.ShowHome = true })
	before := b.tree()
	b.works("another file of the home", "cat "+b.host+"/dotfiles/AGENTS.md", "my-instructions")
	b.refuses("the user's settings", "cat "+b.host+"/.claude/settings.json")
	b.run("echo HACK > " + b.host + "/.claude/settings.json; echo HACK > " + b.host + "/.codex/skills/a/SKILL.md")
	b.works("what is listed", "cat ~/.codex/skills/a/SKILL.md ~/.claude/.credentials.json", "my-skill")
	if b.tree() != before {
		t.Fatal("a bot changed the real folders")
	}
}

func TestBotsRenewASignIn(t *testing.T) {
	b := agentBox(t, nil)
	// As Codex: a new file beside the one the link points to.
	b.works("Codex", `t=$(readlink ~/.codex/auth.json); echo codex-new > "$(dirname "$t")/.auth-x1" && mv "$(dirname "$t")/.auth-x1" "$t"`, "")
	// As Claude Code on Linux: in the folder that the variable names, with locks in it and beside it.
	if goruntime.GOOS == "linux" {
		b.works("Claude", `d=$TEST_SIGNIN_DIR; mkdir $d.lock $d/.refresh.lock && echo '`+newSignIn+`' > $d/.credentials.json.tmp.1 && mv $d/.credentials.json.tmp.1 $d/.credentials.json && rmdir $d/.refresh.lock $d.lock`, "")
	}
	// As Cursor and many others: over the link.
	b.works("over the link", `echo '{"accessToken":"cursor-new"}' > ~/.config/cursor/t && mv ~/.config/cursor/t ~/.config/cursor/auth.json`, "")
	b.works("in a folder", `echo '{"access_token":"kimi-new"}' > ~/.kimi/credentials/t && mv ~/.kimi/credentials/t ~/.kimi/credentials/kimi.json`, "")
	b.sb.signIns.adoptAll()
	b.sb.signIns.pass()
	for path, want := range map[string]string{".codex/auth.json": "codex-new", ".config/cursor/auth.json": "cursor-new", ".kimi/credentials/kimi.json": "kimi-new"} {
		if got := b.file(path); !strings.Contains(got, want) {
			t.Errorf("%s: %q", path, got)
		}
	}
	if got := b.file(".claude/.credentials.json"); goruntime.GOOS == "linux" && got != newSignIn {
		t.Errorf("Claude: %q", got)
	}
	if fi, err := os.Stat(filepath.Join(b.host, ".codex", "auth.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode of the renewed file: %v %v", fi, err)
	}
	b.works("all bots have it", "cat ~/.config/cursor/auth.json; readlink ~/.config/cursor/auth.json", "agent-signin")
	if found, _ := filepath.Glob(filepath.Join(b.host, ".*", ".acorn-*")); len(found) > 0 {
		t.Errorf("left behind: %v", found)
	}
}

// The user signs in again, renews, or signs out.
func TestSignInsFollowTheUser(t *testing.T) {
	b := agentBox(t, nil)
	s := b.sb.signIns
	b.works("before", "cat ~/.claude/.credentials.json", "old")
	later(t, write(t, filepath.Join(b.host, ".claude", ".credentials.json"), newSignIn))
	s.pass()
	shared := filepath.Join(SignInDir(b.data), ".claude", ".credentials.json")
	if got, _ := os.ReadFile(shared); string(got) != sharedNew {
		t.Fatalf("shared: %q", got)
	}
	os.Remove(shared) // a program that was refused
	s.pass()
	if got, _ := os.ReadFile(shared); string(got) != sharedNew || b.file(".claude/.credentials.json") != newSignIn {
		t.Fatalf("a bot signed the user out: %q", got)
	}
	os.Remove(filepath.Join(b.host, ".claude", ".credentials.json"))
	s.pass()
	if exists(shared) {
		t.Fatal("the sign-in is still there after signing out")
	}
	// The server was off while a bot's file became newer, or older.
	for _, newer := range []bool{true, false} {
		real := write(t, filepath.Join(b.host, ".claude", ".credentials.json"), oldSignIn)
		write(t, shared, newSignIn)
		at := time.Now().Add(-time.Hour)
		if !newer {
			os.Chtimes(shared, at.Add(-time.Hour), at.Add(-time.Hour))
		}
		os.Chtimes(real, at, at)
		newSignIns(b.sb.cfg).pass()
		if got := b.file(".claude/.credentials.json"); (got == newSignIn) != newer {
			t.Errorf("after a start, shared newer=%v: %q", newer, got)
		}
	}
}

// What a bot puts into the shared folder instead of a sign-in.
func TestTheServerTakesOnlySignIns(t *testing.T) {
	b := agentBox(t, nil)
	victim := filepath.Join(b.host, "victim")
	os.MkdirAll(victim, 0o755)
	b.works("start", "true", "")
	before := b.tree()
	d := filepath.Join(SignInDir(b.data), ".claude")
	for what, script := range map[string]string{
		"a link to a secret":      "ln -s " + b.host + "/.ssh/id_ed25519 $d/.credentials.json",
		"a link in the folder":    "ln -s ../.codex/auth.json $d/.credentials.json",
		"a pipe":                  "mkfifo $d/.credentials.json",
		"a folder":                "mkdir -p $d/.credentials.json/x",
		"empty tokens":            `echo '{"claudeAiOauth":{"accessToken":"","refreshToken":""}}' > $d/.credentials.json`,
		"nothing":                 ": > $d/.credentials.json",
		"no JSON":                 "echo hello > $d/.credentials.json",
		"a huge file":             "head -c 3000000 /dev/zero > $d/.credentials.json",
		"a file nobody knows":     "echo x > $d/settings.json",
		"the folder is a link":    "rm -rf $d; ln -s " + victim + " $d",
		"a link in the own place": "rm -f ~/.claude/.credentials.json; ln -s " + victim + "/x ~/.claude/.credentials.json",
	} {
		b.run("d=" + d + "; rm -rf $d/.credentials.json; " + script)
		done := make(chan struct{})
		go func() { b.sb.signIns.adoptAll(); b.sb.signIns.pass(); b.sb.prepareAgents(b.dir); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the server hangs", what)
		}
		if after := b.tree(); after != before {
			t.Fatalf("%s changed the real folders:\n%s", what, after)
		}
		if got, _ := os.ReadFile(filepath.Join(d, ".credentials.json")); string(got) != sharedOld {
			t.Errorf("after %s the sign-in is not back: %q", what, got)
		}
		b.works("after "+what, "cat ~/.claude/.credentials.json", "old")
	}
	if e, _ := os.ReadDir(victim); len(e) > 0 {
		t.Fatalf("the server wrote through a link: %v", e)
	}
	// The folders themselves cannot be exchanged for a link either.
	b.run("cd /; for x in " + SignInDir(b.data) + " " + b.dir + " " + b.shared + "; do mv $x " + b.home + "/gone; rm -rf $x; ln -s " + victim + " $x; done")
	for _, p := range []string{SignInDir(b.data), b.dir, b.shared} {
		if fi, err := os.Lstat(p); err != nil || !fi.IsDir() {
			t.Fatalf("%s was replaced: %v", p, err)
		}
	}
}

func TestLocksOfASignInGoBothWays(t *testing.T) {
	b := agentBox(t, nil)
	s := b.sb.signIns
	s.pass()
	real, shared := filepath.Join(b.host, ".claude", ".refresh.lock"), filepath.Join(SignInDir(b.data), ".claude", ".refresh.lock")
	for _, side := range [][2]string{{real, shared}, {shared, real}} {
		os.Mkdir(side[0], 0o700)
		s.pass()
		s.pass()
		if !exists(side[1]) {
			t.Fatalf("no lock at %s", side[1])
		}
		os.Remove(side[0])
		s.pass()
		if exists(side[0]) || exists(side[1]) {
			t.Fatalf("the lock of %s stays", side[0])
		}
	}
	// One that a bot forgot, or keeps on purpose, does not block the user.
	os.Mkdir(shared, 0o700)
	s.pass()
	old := time.Now().Add(-2 * lockAge)
	os.Chtimes(shared, old, old)
	s.pass()
	if exists(real) {
		t.Fatal("an old lock of a bot still blocks the user")
	}
}
