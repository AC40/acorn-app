package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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

	sb, err := New(Config{DataDir: data, ReadOnly: []string{agentsDir}, ReadWrite: []string{shared}})
	if err != nil {
		t.Fatal(err)
	}
	if !sb.Active() {
		t.Skipf("bubblewrap not usable here: %s", sb.Reason())
	}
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

// Review finding 1 and 3: the host is read-only, sign-in folders are shared
// read-write, and agent sessions are private per bot.
func TestSandboxReadOnlyHostAndPrivateSessions(t *testing.T) {
	data := t.TempDir()
	agentHome := t.TempDir()
	annDir := filepath.Join(data, "bots", "ann")
	bobDir := filepath.Join(data, "bots", "bob")
	for _, d := range []string{filepath.Join(annDir, "home"), filepath.Join(bobDir, "home"),
		filepath.Join(agentHome, ".claude", "projects")} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(agentHome, ".claude", ".credentials.json"), []byte("CRED"), 0o600)
	// A session ann had before sessions were private, and the operator's own.
	annProject := filepath.Join(agentHome, ".claude", "projects", claudeProjectName(filepath.Join(annDir, "home")))
	os.MkdirAll(annProject, 0o700)
	os.WriteFile(filepath.Join(annProject, "s.jsonl"), []byte("ANN-SESSION"), 0o600)
	opProject := filepath.Join(agentHome, ".claude", "projects", "-home-operator-work")
	os.MkdirAll(opProject, 0o700)
	os.WriteFile(filepath.Join(opProject, "o.jsonl"), []byte("OPERATOR"), 0o600)

	// A host file outside /tmp and outside the data folder.
	wd, _ := os.Getwd()
	outside, err := os.CreateTemp(wd, "outside-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	outside.WriteString("ORIGINAL")
	outside.Close()
	defer os.Remove(outside.Name())

	sb, err := New(Config{DataDir: data, AgentHome: agentHome, AgentShared: []string{".claude"},
		AgentPrivate: []string{".claude/projects/", ".claude/history.jsonl"}})
	if err != nil {
		t.Fatal(err)
	}
	if !sb.Active() {
		t.Skipf("bubblewrap not usable here: %s", sb.Reason())
	}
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
	// Sign-in folder: readable and writable (token refresh).
	if out, err := run(annDir, "cat "+filepath.Join(agentHome, ".claude", ".credentials.json")+" && echo NEW > "+filepath.Join(agentHome, ".claude", ".credentials.json")); err != nil || out != "CRED" {
		t.Fatalf("credentials: %q %v", out, err)
	}
	if b, _ := os.ReadFile(filepath.Join(agentHome, ".claude", ".credentials.json")); string(b) != "NEW\n" {
		t.Fatalf("credential write lost: %q", b)
	}
	// ann sees her migrated session, not the operator's.
	projects := filepath.Join(agentHome, ".claude", "projects")
	out, err := run(annDir, "cat "+projects+"/*/*.jsonl")
	if err != nil || !strings.Contains(out, "ANN-SESSION") || strings.Contains(out, "OPERATOR") {
		t.Fatalf("ann projects: %q %v", out, err)
	}
	// ann writes a new session; bob sees neither.
	run(annDir, "mkdir -p "+projects+"/x && echo ANN-NEW > "+projects+"/x/n.jsonl")
	out, _ = run(bobDir, "cat "+projects+"/*/*.jsonl 2>/dev/null; ls "+projects)
	if strings.Contains(out, "ANN") || strings.Contains(out, "OPERATOR") {
		t.Fatalf("bob sees other sessions: %q", out)
	}
	if _, err := os.Stat(filepath.Join(projects, "x")); err == nil {
		t.Fatal("ann's new session leaked into the shared folder")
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
	os.WriteFile(filepath.Join(hostHome, ".claude", "cred"), []byte("SIGNIN"), 0o600)
	os.WriteFile(filepath.Join(tools, "tool"), []byte("#!/bin/sh\necho ran\n"), 0o755)
	os.WriteFile(filepath.Join(install, "thing"), []byte("#!/bin/sh\necho linked\n"), 0o755)
	if err := os.Symlink(filepath.Join(install, "thing"), filepath.Join(localBin, "thing")); err != nil {
		t.Fatal(err)
	}

	cfg := Config{DataDir: data, HostHome: hostHome, Path: localBin + ":/usr/bin:/bin",
		AgentHome: hostHome, AgentShared: []string{".claude"}}
	sb, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !sb.Active() {
		t.Skipf("bubblewrap not usable here: %s", sb.Reason())
	}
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
	// The sign-in folder is still there, and the bot's own home is writable.
	if out, err := run(sb, "cat "+filepath.Join(hostHome, ".claude", "cred")+" && echo ok > "+filepath.Join(home, "f")); err != nil || out != "SIGNIN" {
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
