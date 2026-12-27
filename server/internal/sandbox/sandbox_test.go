package sandbox

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// usable makes a sandbox, or skips the test when bubblewrap does not work
// here. ACORN_SANDBOX=bwrap makes that a failure, as it does for the server.
func usable(t *testing.T, cfg Config) *Sandbox {
	t.Helper()
	cfg.Mode = Mode(os.Getenv("ACORN_SANDBOX"))
	sb, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if sb.Kind() != ModeBwrap {
		t.Skipf("bubblewrap not usable here: %s", sb.Reason())
	}
	return sb
}

func TestSandboxHidesDataDir(t *testing.T) {
	data := t.TempDir()
	botDir := filepath.Join(data, "bots", "ann")
	home := filepath.Join(botDir, "home")
	shared := filepath.Join(data, "shared")
	agentsDir := filepath.Join(data, "agents")
	for _, d := range []string{home, shared, agentsDir, filepath.Join(data, "bots", "bob", "home")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(data, "master.key"), []byte("KEY"), 0o600)
	os.WriteFile(filepath.Join(data, "acorn.db"), []byte("DB"), 0o600)
	os.WriteFile(filepath.Join(agentsDir, "tool"), []byte("T"), 0o644)

	sb := usable(t, Config{DataDir: data, ReadOnly: []string{agentsDir}, ReadWrite: []string{shared}})
	wrap := sb.For(botDir)
	run := func(script string) (string, error) {
		name, args := wrap("/bin/sh", []string{"-c", script})
		cmd := exec.Command(name, args...)
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := run("cat " + filepath.Join(data, "master.key")); err == nil || strings.Contains(out, "KEY") {
		t.Fatalf("master.key readable: %q %v", out, err)
	}
	if out, err := run("cat " + filepath.Join(data, "acorn.db")); err == nil || strings.Contains(out, "DB") {
		t.Fatalf("acorn.db readable: %q %v", out, err)
	}
	if out, err := run("ls " + filepath.Join(data, "bots")); err != nil || strings.Contains(out, "bob") {
		t.Fatalf("other bot visible: %q %v", out, err)
	}
	if out, err := run("echo hi > " + filepath.Join(home, "f") + " && echo s > " + filepath.Join(shared, "g") + " && cat " + filepath.Join(agentsDir, "tool")); err != nil || out != "T" {
		t.Fatalf("home/shared/agents: %q %v", out, err)
	}
	if _, err := run("echo x > " + filepath.Join(agentsDir, "tool")); err == nil {
		t.Fatal("agents dir is writable")
	}
	if b, _ := os.ReadFile(filepath.Join(home, "f")); string(b) != "hi\n" {
		t.Fatalf("home write lost: %q", b)
	}
}

func TestSandboxOff(t *testing.T) {
	sb, err := New(Config{Mode: ModeOff, DataDir: t.TempDir()})
	if err != nil || sb.Active() || sb.For("/x") != nil {
		t.Fatalf("off: %v %v", err, sb.Active())
	}
	if _, err := New(Config{Mode: "nope", DataDir: t.TempDir()}); err == nil {
		t.Fatal("bad mode accepted")
	}
}

// The host is read-only, the sign-in is shared, and agent sessions are
// private per bot.
func TestSandboxReadOnlyHostAndPrivateSessions(t *testing.T) {
	data := t.TempDir()
	agentHome := t.TempDir()
	annDir := filepath.Join(data, "bots", "ann")
	bobDir := filepath.Join(data, "bots", "bob")
	for _, d := range []string{filepath.Join(annDir, "home"), filepath.Join(bobDir, "home"),
		filepath.Join(agentHome, ".claude", "projects")} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(agentHome, ".claude", ".credentials.json"), []byte(oldSignIn), 0o600)
	// A session of the operator.
	opProject := filepath.Join(agentHome, ".claude", "projects", "-home-operator-work")
	os.MkdirAll(opProject, 0o700)
	os.WriteFile(filepath.Join(opProject, "o.jsonl"), []byte("OPERATOR"), 0o600)

	// A host file outside /tmp and outside the data folder.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("the folder of this test is gone: %v", err) // CreateTemp would take /tmp, where a bot may write
	}
	outside, err := os.CreateTemp(wd, "outside-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	outside.WriteString("ORIGINAL")
	outside.Close()
	defer os.Remove(outside.Name())

	sb := usable(t, Config{DataDir: data, AgentHome: agentHome, AgentDirs: testAgents()})
	run := func(botDir, script string) (string, error) {
		name, args := sb.For(botDir)("/bin/sh", []string{"-c", script})
		out, err := exec.Command(name, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := run(annDir, "echo HACK > "+outside.Name()); err == nil {
		t.Fatalf("host file writable: %q", out)
	}
	if b, _ := os.ReadFile(outside.Name()); string(b) != "ORIGINAL" {
		t.Fatalf("host file changed: %q", b)
	}
	// The sign-in: every bot has it, and the server takes over a renewed one.
	signIn := filepath.Join("agent-private", ".claude", ".credentials.json")
	if out, err := run(annDir, "cd "+annDir+" && cat "+signIn+" && cat > $(readlink "+signIn+") <<'E'\n"+newSignIn+"\nE"); err != nil || out != sharedOld {
		t.Fatalf("credentials: %q %v", out, err)
	}
	sb.signIns.pass()
	if b, _ := os.ReadFile(filepath.Join(agentHome, ".claude", ".credentials.json")); strings.TrimSpace(string(b)) != newSignIn {
		t.Fatalf("credential write lost: %q", b)
	}
	// ann writes a session and finds it again, without the operator's.
	projects := filepath.Join("home", ".claude", "projects")
	run(annDir, "cd "+annDir+" && mkdir -p "+projects+"/x && echo ANN-NEW > "+projects+"/x/n.jsonl")
	out, err := run(annDir, "cat "+annDir+"/"+projects+"/*/*.jsonl")
	if err != nil || out != "ANN-NEW" {
		t.Fatalf("ann projects: %q %v", out, err)
	}
	// The folder they lie in stays where it is: she could put a link there.
	if out, err = run(annDir, "cd "+annDir+" && mv agent-private gone || rm -rf agent-private; ln -s "+agentHome+" agent-private"); err == nil {
		if fi, err := os.Lstat(filepath.Join(annDir, "agent-private")); err != nil || !fi.IsDir() {
			t.Fatalf("ann replaced a folder: %q %v", out, err)
		}
	}
	// bob sees neither.
	out, _ = run(bobDir, "cat "+bobDir+"/"+projects+"/*/*.jsonl "+annDir+"/"+projects+"/*/*.jsonl "+agentHome+"/.claude/projects/*/*.jsonl")
	if strings.Contains(out, "ANN") || strings.Contains(out, "OPERATOR") {
		t.Fatalf("bob sees other sessions: %q", out)
	}
	if _, err := os.Stat(filepath.Join(agentHome, ".claude", "projects", "x")); err == nil {
		t.Fatal("ann's new session leaked into the shared folder")
	}
}

// A bot changes everything it can reach in its own folder and hopes that the
// next process gets more bound into it. The same must hold when it had the
// chance before, while bots ran without a sandbox.
func TestABotCannotChooseWhatTheNextProcessSees(t *testing.T) {
	for name, c := range map[string]struct {
		plant string // runs in ann's folder; $DATA and $CLAUDE are the places it wants to see, $OWN is its own folder
		read  string
	}{
		"a session folder is a link": {
			"rm -rf agent-private; mkdir -p agent-private/.claude && ln -s $DATA agent-private/.claude/projects", "cat $OWN/projects/master.key $CLAUDE/projects/master.key"},
		"the folder above is a link": {
			"rm -rf agent-private; mkdir home/p; ln -s $DATA home/p/projects; mkdir -p agent-private; ln -s ../home/p agent-private/.claude", "cat $OWN/projects/master.key $CLAUDE/projects/master.key"},
		"a session file is a link": {
			"rm -rf agent-private; mkdir -p agent-private/.claude && ln -s $DATA/master.key agent-private/.claude/history.jsonl", "cat $OWN/history.jsonl $CLAUDE/history.jsonl"},
		"a file stands where the session folder goes": {
			"rm -rf agent-private; mkdir -p agent-private/.claude && touch agent-private/.claude/projects", "cat $OWN/projects/*/*.jsonl $CLAUDE/projects/*/*.jsonl"},
		"a folder stands where the session file goes": {
			"rm -rf agent-private; mkdir -p agent-private/.claude/history.jsonl", "cat $OWN/history.jsonl $CLAUDE/history.jsonl"},
		"the folder of all sessions is a link": {
			"rm -rf agent-private; ln -s $DATA agent-private", "cat $DATA/bots/ann/agent-private/master.key"},
		"the home is a link": {
			"mv home old; ln -s $CLAUDE home", "cat $DATA/bots/ann/home/history.jsonl"},
	} {
		for _, inside := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, sandboxed %v", name, inside), func(t *testing.T) {
				data, agentHome := t.TempDir(), t.TempDir()
				botDir, claude := filepath.Join(data, "bots", "ann"), filepath.Join(agentHome, ".claude")
				for _, d := range []string{filepath.Join(botDir, "home"), filepath.Join(claude, "projects", "work")} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				for _, p := range []string{filepath.Join(data, "master.key"), filepath.Join(claude, "projects", "work", "o.jsonl"), filepath.Join(claude, "history.jsonl")} {
					if err := os.WriteFile(p, []byte("SECRET"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				sb := usable(t, Config{DataDir: data, AgentHome: agentHome, AgentDirs: testAgents(), Log: slog.New(slog.DiscardHandler)})
				words := strings.NewReplacer("$DATA", data, "$CLAUDE", claude, "$OWN", filepath.Join(botDir, "home", ".claude"))
				path, args := "/bin/sh", []string{"-c", "cd " + botDir + "; " + words.Replace(c.plant)}
				if inside {
					path, args = sb.For(botDir)(path, args)
				}
				_ = exec.Command(path, args...).Run() // inside, most of it is refused
				if fi, err := os.Lstat(filepath.Join(botDir, "home")); inside && (err != nil || !fi.IsDir()) {
					t.Fatal("the server would follow the bot out of its home")
				}
				path, args = sb.For(botDir)("/bin/sh", []string{"-c", words.Replace(c.read) + "; echo; echo started"})
				out, err := exec.Command(path, args...).CombinedOutput()
				if strings.Contains(string(out), "SECRET") {
					t.Fatalf("the bot reads what it may not: %q", out)
				}
				if err != nil || !strings.Contains(string(out), "started") {
					t.Fatalf("the bot no longer starts: %q %v", out, err)
				}
			})
		}
	}
}

func TestSandboxHidesTheServerUsersHome(t *testing.T) {
	// Not under /tmp: the sandbox hides /tmp anyway, which would prove nothing.
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no cache folder to make a test home in")
	}
	os.MkdirAll(cache, 0o755)
	root, err := os.MkdirTemp(cache, "acorn-sandbox-test-")
	if err != nil {
		t.Skipf("cannot make a test home: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	hostHome := filepath.Join(root, "home", "op")
	data := filepath.Join(hostHome, ".acorn")
	botDir := filepath.Join(data, "bots", "ann")
	home := filepath.Join(botDir, "home")
	tools := filepath.Join(hostHome, ".nvm", "bin")
	install := filepath.Join(hostHome, ".local", "share", "thing")
	localBin := filepath.Join(hostHome, ".local", "bin")
	for _, d := range []string{home, tools, install, localBin, filepath.Join(hostHome, ".ssh"), filepath.Join(hostHome, "work"), filepath.Join(hostHome, ".claude")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(hostHome, ".ssh", "id_ed25519"), []byte("PRIVATE"), 0o600)
	os.WriteFile(filepath.Join(hostHome, "work", ".env"), []byte("TOKEN"), 0o600)
	os.WriteFile(filepath.Join(hostHome, ".claude", ".credentials.json"), []byte(`{"token":"SIGNIN"}`), 0o600)
	os.WriteFile(filepath.Join(tools, "tool"), []byte("#!/bin/sh\necho ran\n"), 0o755)
	os.WriteFile(filepath.Join(install, "thing"), []byte("#!/bin/sh\necho linked\n"), 0o755)
	if err := os.Symlink(filepath.Join(install, "thing"), filepath.Join(localBin, "thing")); err != nil {
		t.Fatal(err)
	}

	cfg := Config{DataDir: data, HostHome: hostHome, Path: localBin + ":/usr/bin:/bin",
		AgentHome: hostHome, AgentDirs: testAgents()}
	sb := usable(t, cfg)
	run := func(sb *Sandbox, script string) (string, error) {
		name, args := sb.For(botDir)("/bin/sh", []string{"-c", script})
		cmd := exec.Command(name, args...)
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	for _, secret := range []string{filepath.Join(hostHome, ".ssh", "id_ed25519"), filepath.Join(hostHome, "work", ".env")} {
		if out, err := run(sb, "cat "+secret); err == nil || strings.Contains(out, "PRIVATE") || strings.Contains(out, "TOKEN") {
			t.Fatalf("%s readable: %q %v", secret, out, err)
		}
	}
	if out, err := run(sb, "ls -A "+hostHome); err != nil || strings.Contains(out, ".ssh") || strings.Contains(out, "work") {
		t.Fatalf("home listing: %q %v", out, err)
	}
	// Programs still run: a tool folder, and a link on PATH into an install folder.
	if out, err := run(sb, filepath.Join(tools, "tool")+" && "+filepath.Join(localBin, "thing")); err != nil || out != "ran\nlinked" {
		t.Fatalf("tools: %q %v", out, err)
	}
	if _, err := run(sb, "echo x > "+filepath.Join(tools, "tool")); err == nil {
		t.Fatal("a tool folder is writable")
	}
	// The sign-in is still there, and the bot's own home is writable.
	if out, err := run(sb, "cat "+filepath.Join(botDir, "agent-private", ".claude", ".credentials.json")+" && echo ok > "+filepath.Join(home, "f")); err != nil || !strings.Contains(out, "SIGNIN") {
		t.Fatalf("sign-in folder or bot home: %q %v", out, err)
	}

	cfg.ShowHome = true
	open, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := run(open, "cat "+filepath.Join(hostHome, "work", ".env")); err != nil || out != "TOKEN" {
		t.Fatalf("ShowHome: %q %v", out, err)
	}
}
