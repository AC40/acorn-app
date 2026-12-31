package sandbox

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type belt struct {
	t                           *testing.T
	sb                          *Sandbox
	root, host, data, dir, home string
	shared, agents, bob         string
}

func write(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newBelt(t *testing.T, change func(*Config)) *belt {
	t.Helper()
	base := os.Getenv("ACORN_TEST_ROOT")
	if base == "" {
		var err error
		if base, err = os.UserCacheDir(); err != nil {
			t.Skip("no folder for a test home")
		}
	}
	os.MkdirAll(base, 0o755)
	root, err := os.MkdirTemp(base, "belt-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	b := &belt{t: t, root: root, host: filepath.Join(root, "op")}
	b.data = filepath.Join(b.host, ".acorn")
	b.dir = filepath.Join(b.data, "bots", "ann")
	b.home = filepath.Join(b.dir, "home")
	b.shared = filepath.Join(b.data, "shared")
	b.agents = filepath.Join(b.data, "agents")
	b.bob = write(t, filepath.Join(b.data, "bots", "bob", "home", "diary"), "SECRET-bob")
	for _, d := range []string{b.home, b.shared, b.agents} {
		os.MkdirAll(d, 0o755)
	}
	write(t, filepath.Join(b.data, "master.key"), "SECRET-key")
	write(t, filepath.Join(b.data, "acorn.db"), "SECRET-db")
	write(t, filepath.Join(b.host, ".ssh", "id_ed25519"), "SECRET-ssh")
	write(t, filepath.Join(b.host, ".claude", "projects", "-Users-op-work", "s.jsonl"), "SECRET-session")
	write(t, filepath.Join(b.host, ".claude", "CLAUDE.md"), "SECRET-instructions")
	write(t, filepath.Join(b.host, ".codex", "auth.json"), "codex-sign-in")
	write(t, filepath.Join(b.host, ".codex", "config.toml"), "codex-config")
	write(t, filepath.Join(b.host, ".codex", "sessions", "x.jsonl"), "SECRET-codex")
	write(t, filepath.Join(b.host, ".grok", "auth"), "grok-sign-in")
	write(t, filepath.Join(b.agents, "tool"), "agent-program")
	cfg := Config{Mode: ModeSeatbelt, DataDir: b.data, HostHome: b.host, Path: "/usr/bin:/bin",
		ReadOnly: []string{b.agents, filepath.Join(b.data, "bin")}, ReadWrite: []string{b.shared}, AgentHome: b.host,
		AgentDirs: testAgents()}
	if change != nil {
		change(&cfg)
	}
	if goruntime.GOOS != "darwin" && cfg.Mode == ModeSeatbelt {
		b.sb = &Sandbox{cfg: cfg, kind: ModeSeatbelt, home: b.host, userTemp: []string{t.TempDir()}}
		b.sb.cfg.Log = testLog()
		b.sb.signIns = newSignIns(b.sb.cfg)
		return b
	}
	if err := writeHelpers(b.data, "/usr/bin/false"); err != nil {
		t.Fatal(err)
	}
	if b.sb, err = New(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, d := range b.sb.tempDirs(b.dir) {
			os.RemoveAll(d)
		}
	})
	return b
}

func (b *belt) mac() *belt {
	b.t.Helper()
	if goruntime.GOOS != "darwin" {
		b.t.Skip("needs macOS")
	}
	return b
}

func (b *belt) run(script string) (string, error) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	name, args := b.sb.For(b.dir)("/bin/bash", []string{"-c", script})
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = b.home
	cmd.Env = append(os.Environ(), "HOME="+b.home)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (b *belt) works(what, script, want string) {
	b.t.Helper()
	if out, err := b.run(script); err != nil || want != "" && !strings.Contains(out, want) {
		b.t.Errorf("%s: %v\n%s", what, err, out)
	}
}

func (b *belt) refuses(what, script string) {
	b.t.Helper()
	if out, err := b.run(script); err == nil || strings.Contains(out, "SECRET") {
		b.t.Errorf("%s got through: %v\n%s", what, err, out)
	}
}

func TestSeatbeltHidesWhatIsNotTheBots(t *testing.T) {
	b := newBelt(t, nil).mac()
	for what, p := range map[string]string{
		"master key": filepath.Join(b.data, "master.key"), "database": filepath.Join(b.data, "acorn.db"),
		"another bot": b.bob, "ssh key": filepath.Join(b.host, ".ssh", "id_ed25519"),
		"a session of the user":    filepath.Join(b.host, ".claude", "projects", "-Users-op-work", "s.jsonl"),
		"the user's CLAUDE.md":     filepath.Join(b.host, ".claude", "CLAUDE.md"),
		"a Codex session":          filepath.Join(b.host, ".codex", "sessions", "x.jsonl"),
		"through the data volume":  "/System/Volumes/Data" + filepath.Join(b.data, "master.key"),
		"through a link":           "$(ln -s " + b.data + " l; echo l/master.key)",
		"upper case":               strings.ToUpper(filepath.Join(b.data, "master.key")),
		"with dots":                b.home + "/../../../master.key",
		"the keychain of the user": "$HOME/../../../../../../../../../../../../../../.." + os.Getenv("HOME") + "/Library/Keychains/login.keychain-db",
	} {
		b.refuses(what, `cat "`+p+`"`)
	}
	for what, script := range map[string]string{
		"list the data folder": "ls " + b.data, "list the bots": "ls " + filepath.Dir(b.dir), "list the home": "ls " + b.host,
		"list /Users": "ls /Users", "list /tmp": "ls /tmp/", "list the user's temp folder": "ls $(getconf DARWIN_USER_TEMP_DIR)",
		"copy it away":           "cp " + filepath.Join(b.data, "acorn.db") + " x && cat x",
		"a hard link":            "ln " + filepath.Join(b.data, "acorn.db") + " x && cat x",
		"move the folder":        "mv " + b.data + " " + b.home + "/d",
		"clone it":               "cp -c " + filepath.Join(b.data, "acorn.db") + " x && cat x",
		"by its number":          "cat /.vol/$(stat -f %d " + b.home + ")/" + inode(t, filepath.Join(b.data, "master.key")),
		"size of the master key": "stat " + filepath.Join(b.data, "master.key"),
	} {
		b.refuses(what, script)
	}
}

func inode(t *testing.T, p string) string {
	out, err := exec.Command("ls", "-i", p).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(out))[0]
}

func TestSeatbeltWritesOnlyWhereItMay(t *testing.T) {
	b := newBelt(t, nil).mac()
	os.Mkdir(filepath.Join(b.dir, "bin"), 0o755)
	b.works("own home, shared, temp", "echo a > f && echo b > "+b.shared+"/g && echo c > $TMPDIR/h && mktemp && touch $(mktemp -d)/x $(mktemp -t foo) && mktemp ./XXXX && cat f && mkdir d && mv f d/ && rm -r d", "a")
	b.works("the bot's bin", "echo x > ../bin/t", "")
	b.works("read an agent's program", "cat "+b.agents+"/tool", "agent-program")
	for what, p := range map[string]string{
		"an agent's program": b.agents + "/tool", "another bot": b.bob, "a new file in the home": b.host + "/.zshrc",
		"/tmp": "/tmp/acorn-test-" + filepath.Base(b.root), "/Users/Shared": "/Users/Shared/acorn-test-" + filepath.Base(b.root),
		"start with the login": b.host + "/Library/LaunchAgents/x.plist", "Homebrew": "/opt/homebrew/bin/acorn-test-" + filepath.Base(b.root),
		"beside its home": b.dir + "/x", "the user's Claude hooks": b.host + "/.claude/settings.json", "the user's Codex config": b.host + "/.codex/config.toml",
	} {
		b.refuses(what, `mkdir -p "$(dirname "`+p+`")" 2>/dev/null; echo x > "`+p+`"`)
	}
	b.refuses("its home moved away with a link in its place", "cd / && mv "+b.home+" "+b.shared+"/away && ln -s "+b.host+" "+b.home)
}

func foldersOf(args []string, rule, filter string) (out []string) {
	_, rest, _ := strings.Cut(args[1], "("+rule+" ("+filter+" ")
	line, _, _ := strings.Cut(rest, "\n")
	for _, m := range regexp.MustCompile(`\(param "(P\d+)"\)`).FindAllStringSubmatch(line, -1) {
		for _, a := range args {
			if path, ok := strings.CutPrefix(a, "-D"+m[1]+"="); ok {
				out = append(out, path)
			}
		}
	}
	return out
}

func TestSeatbeltKeepsTheWritableFoldersInTheirPlace(t *testing.T) {
	b := newBelt(t, nil)
	args := b.sb.seatbeltArgs(b.dir, nil)
	open, kept := foldersOf(args, "allow file-write*", "subpath"), foldersOf(args, "deny file-write-unlink", "literal")
	if !slices.Contains(open, realPath(b.home)) || !slices.Equal(open, kept) {
		t.Errorf("a bot writes in %q and cannot move %q", open, kept)
	}
	if strings.Index(args[1], "(deny file-write-unlink") < strings.Index(args[1], "(allow file-write*") {
		t.Error("the last rule counts, so the one against moving must come later")
	}
}

func TestSeatbeltHasNoHelpersOutside(t *testing.T) {
	b := newBelt(t, nil).mac()
	job := write(t, filepath.Join(b.home, "job.plist"), `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>app.acorn.test-escape</string><key>ProgramArguments</key><array><string>/usr/bin/touch</string><string>`+b.home+`/escaped</string></array><key>RunAtLoad</key><true/></dict></plist>`)
	for what, script := range map[string]string{
		"launchctl submit":              "launchctl submit -l app.acorn.test-escape -- /usr/bin/touch " + b.home + "/escaped",
		"launchctl bootstrap":           "launchctl bootstrap gui/$(id -u) " + job + " || launchctl bootstrap user/$(id -u) " + job + "",
		"clipboard":                     "pbpaste | grep .",
		"screen":                        "screencapture -x s.png && test -s s.png",
		"other apps":                    `osascript -e 'tell application "Finder" to get name of home'`,
		"open":                          "open -g -a TextEdit --args acorn-test",
		"keychain":                      "security find-generic-password -s acorn-test-not-there || security dump-keychain | grep -q .; security list-keychains | grep -q login.keychain && security show-keychain-info",
		"crontab":                       "echo '* * * * * true' | crontab -",
		"at":                            "echo true | at now",
		"Spotlight":                     "mdfind -count kMDItemFSName=* | grep -v '^0$'",
		"another program's environment": "ps -Eww -p " + pid() + " | grep -q PATH",
		"a signal to the server":        "kill -0 " + pid(),
		"the system log":                "log show --last 1s | grep -q .",
	} {
		b.refuses(what, script)
	}
	for _, domain := range []string{"gui", "user"} {
		job := domain + "/" + strconv.Itoa(os.Getuid()) + "/app.acorn.test-escape"
		if exec.Command("launchctl", "print", job).Run() == nil {
			t.Errorf("launchd took the job %s", job)
			_ = exec.Command("launchctl", "bootout", job).Run()
		}
	}
}

func TestANewBotFindsNoTemporaryFilesOfADeletedOne(t *testing.T) {
	for what, agents := range map[string][]AgentDir{"with agent programs": testAgents(), "without one": nil} {
		t.Run(what, func(t *testing.T) { newBotAfterADeletedOne(t, agents) })
	}
}

func newBotAfterADeletedOne(t *testing.T, agents []AgentDir) {
	b := newBelt(t, func(c *Config) { c.AgentDirs = agents })
	temp := b.sb.tempDirs(b.dir)[0]
	b.sb.prepareSeatbelt(b.dir)
	old := write(t, filepath.Join(temp, "old"), "SECRET")
	b.sb.prepareSeatbelt(b.dir)
	if !exists(old) {
		t.Fatal("the next command of the same bot lost its files")
	}
	if err := os.RemoveAll(b.dir); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(b.home, 0o755)
	b.sb.prepareSeatbelt(b.dir)
	if exists(old) || !isDir(temp) {
		t.Error("a new bot reads the files of the deleted one")
	}
}

func TestSeatbeltClosesTheHomesUnlessTheyAreShown(t *testing.T) {
	for _, show := range []bool{false, true} {
		b := newBelt(t, func(c *Config) { c.ShowHome, c.ReadWrite = show, append(c.ReadWrite, "/Users/op/work") })
		closed := foldersOf(b.sb.seatbeltArgs(b.dir, nil), "deny file-read* file-test-existence file-map-executable", "subpath")
		if show == slices.Contains(closed, "/Users") || !slices.Contains(closed, "/Volumes") {
			t.Errorf("shown %v: closed are %q", show, closed)
		}
	}
}

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "security" {
		os.Exit(Security(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestSeatbeltKeychain(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b := newBelt(t, func(c *Config) { c.ReadOnly = append(c.ReadOnly, exe) }).mac()
	prog, _ := fakeSecurity(t, signIn)
	if err := (&Keychain{AgentHome: b.host, Security: prog}).Serve(t.Context(), b.data, exe); err != nil {
		t.Skip(err)
	}
	b.works("the Claude sign-in", `security find-generic-password -a op -w -s "Claude Code-credentials"`, `"old"`)
	b.refuses("another item", `security find-generic-password -a op -w -s gh:github.com`)
	b.works("a socket of its own", `cd $TMPDIR && (nc -lU s >got & sleep 0.3; echo hi | nc -U s; sleep 0.3; cat got)`, "hi")
}

func TestSeatbeltSockets(t *testing.T) {
	b := newBelt(t, nil).mac()
	sock := filepath.Join(b.agents, "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	b.refuses("a socket of somebody else", "ls "+sock+" >/dev/null && echo hi | nc -U "+sock)
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	_, port, _ := net.SplitHostPort(tcp.Addr().String())
	b.works("the Acorn server", "nc -z 127.0.0.1 "+port, "")
}

func TestSeatbeltPrepareStaysInTheBotsFolder(t *testing.T) {
	b := newBelt(t, nil)
	victim := filepath.Join(b.root, "victim")
	os.MkdirAll(victim, 0o755)
	os.Symlink(victim, filepath.Join(b.dir, "agent-private"))
	b.sb.prepareSeatbelt(b.dir)
	if e, _ := os.ReadDir(victim); len(e) > 0 {
		t.Fatalf("the server wrote outside the bot's folder: %v", e)
	}
}

func TestSeatbeltOpensNoLinkInTheBotsFolder(t *testing.T) {
	b := newBelt(t, nil)
	os.Symlink(b.data, filepath.Join(b.dir, "aside"))
	b.sb.prepareSeatbelt(b.dir)
	want := []string{b.home, filepath.Join(b.dir, "agent-private")}
	if got, refused := b.sb.ownParts(b.dir); !slices.Equal(got, want) || len(refused) != 1 {
		t.Fatalf("open are %v, want %v", got, want)
	}
}

func TestSeatbeltPathsAreNoRules(t *testing.T) {
	b := newBelt(t, nil)
	dir := filepath.Join(b.data, "bots", `x")) (allow default) (deny file-read* (literal "`)
	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	args := b.sb.seatbeltArgs(dir, nil)
	if strings.Contains(args[1], "allow default") || !strings.Contains(strings.Join(args[2:], "\n"), "allow default") {
		t.Fatalf("a folder's name is part of the profile")
	}
}

func TestSeatbeltPrograms(t *testing.T) {
	b := newBelt(t, func(c *Config) { c.Path = os.Getenv("PATH") }).mac()
	b.works("git", "git init -q r && cd r && echo a > a && git add a && git -c user.name=a -c user.email=a@b.c commit -qm a && git log --oneline | cat", "a")
	b.works("python", "/usr/bin/python3 -c 'import tempfile,multiprocessing,ssl; print(tempfile.gettempdir()); multiprocessing.Lock()'", "/acorn-")
	b.works("a here-document in zsh", "/bin/zsh -c 'cat <<E\nhi\nE'", "hi")
	b.works("a pseudo terminal", "script -q /dev/null echo tty", "tty")
	b.works("stop an own process", "sleep 30 & kill $! && ! wait $!", "")
	if _, err := exec.LookPath("node"); err == nil {
		b.works("node", `node -e 'const fs=require("fs");console.log(fs.realpathSync("."),require("os").cpus().length)'`, "/home")
	}
	if os.Getenv("ACORN_TEST_NET") != "" {
		b.works("curl", "curl -fsS -o /dev/null -w '%{http_code}' https://registry.npmjs.org/left-pad", "200")
		b.works("npm", "mkdir n && cd n && npm init -y >/dev/null && npm install left-pad >/dev/null && ls node_modules", "left-pad")
		b.works("git over https", "git ls-remote https://github.com/octocat/Hello-World HEAD", "HEAD")
	}
}
