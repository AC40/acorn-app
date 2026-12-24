// Package sandbox runs bot processes under bubblewrap (D13).
//
// The whole file system is read-only inside the sandbox. The HOME of the
// user who runs the server is hidden behind an empty tmpfs, so a bot cannot
// read that user's SSH keys, tokens or other projects; only the folders that
// hold programs (Node, the agent programs, folders on PATH) are bound back,
// read-only (see HostHome). The Acorn data
// folder (master.key, acorn.db, other bots) is hidden behind an empty tmpfs;
// only what the bot needs is bound back: its own folder (home + bin,
// read-write), the shared folder (read-write), the agents install folder and
// the Acorn bin folder (read-only). /tmp, /var/tmp and the user's runtime
// folder (/run/user/UID, with the session bus) are private tmpfs. The agent
// sign-in folders in the operator's HOME (~/.claude, ~/.codex, ...) are bound
// read-write so one sign-in serves every bot, but the session and history
// folders inside them are replaced per bot, so bots cannot read each other's
// transcripts. Network stays on. Bots install user-level tools into their
// own HOME.
//
// Mode (ACORN_SANDBOX): "auto" (default) uses bubblewrap when it works and
// falls back to no sandbox with a logged reason; "bwrap" requires it;
// "off" never uses it.
package sandbox

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"acorn/internal/runtime"
)

// Modes.
const (
	ModeAuto  = "auto"
	ModeBwrap = "bwrap"
	ModeOff   = "off"
)

// Config describes the folders of one data dir.
type Config struct {
	Mode    string // auto | bwrap | off ("" = auto)
	DataDir string // hidden as a whole
	// ReadOnly are folders inside DataDir bound back read-only (agents
	// install folder, Acorn bin folder).
	ReadOnly []string
	// ReadWrite are folders inside DataDir every bot may write (shared).
	ReadWrite []string
	// AgentHome is the HOME agents sign in with. AgentShared (paths relative
	// to it) are bound read-write; AgentPrivate (relative, "/" suffix =
	// folder) are replaced by per-bot copies under <botDir>/agent-private.
	AgentHome    string
	AgentShared  []string
	AgentPrivate []string
	// HostHome is the HOME of the user who runs the server. It is hidden as
	// a whole, except for the folders that hold programs: the tool folders
	// in toolRoots, the "bin" folders of PATH that are inside it, what their
	// symlinks point to, and HomeAllow. "" hides nothing (ShowHome too).
	HostHome string
	// ShowHome leaves HostHome readable (ACORN_SANDBOX_HOME=show).
	ShowHome bool
	// HomeAllow are more paths inside HostHome to show read-only, absolute
	// or relative to it (ACORN_SANDBOX_HOME_ALLOW, separated by ":").
	HomeAllow []string
	// Path is the PATH to look for programs in (default: the server's).
	Path string
	Log  *slog.Logger
}

// Sandbox wraps commands for bots.
type Sandbox struct {
	cfg    Config
	bwrap  string
	active bool
	reason string
	// home is the folder hidden from bots ("" = none); homeShown are the
	// paths inside it that stay readable, parents before children.
	home      string
	homeShown []string
}

// toolRoots are folders in a HOME where programs and their libraries live:
// version managers and user-level installs. They hold no credentials.
var toolRoots = []string{
	".nvm", ".volta", ".fnm", ".local/share/fnm", ".bun", ".deno", ".npm-global", ".local/share/pnpm",
	".cargo/bin", ".rustup", "go/bin", ".pyenv", ".asdf", ".local/share/mise", ".rbenv", ".sdkman",
	".local/share/acorn", // Node.js from the installer
	".local/bin", ".local/lib", ".local/share/claude", ".nix-profile", ".linuxbrew",
}

// inside reports whether p is dir or below it.
func inside(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

// shownInHome lists what stays readable of a hidden home.
func shownInHome(home, dataDir, path string, allow []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		// Never the home itself, never anything of the data folder.
		if !inside(p, home) || p == home || inside(p, dataDir) || inside(dataDir, p) || seen[p] {
			return
		}
		if _, err := os.Stat(p); err != nil {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, rel := range toolRoots {
		add(filepath.Join(home, rel))
	}
	for _, p := range allow {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(home, p)
		}
		add(p)
	}
	for _, dir := range filepath.SplitList(path) {
		// Only folders named "bin": a personal scripts folder on PATH may
		// hold more than programs. HomeAllow adds what else bots should see.
		if dir == "" || !filepath.IsAbs(dir) || !inside(filepath.Clean(dir), home) || filepath.Base(filepath.Clean(dir)) != "bin" {
			continue
		}
		add(dir)
		// A program here is often a link into an install folder elsewhere
		// in the home (~/.local/bin/x -> ~/.local/share/x/versions/1).
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if target, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name())); err == nil {
				add(target)
			}
		}
	}
	// Parents before children, and no path below one that is already shown.
	sortStrings(out)
	var kept []string
	for _, p := range out {
		covered := false
		for _, k := range kept {
			if inside(p, k) {
				covered = true
				break
			}
		}
		if !covered {
			kept = append(kept, p)
		}
	}
	return kept
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// hideHome works out which folder to hide and what of it stays readable.
func (s *Sandbox) hideHome() {
	home := s.cfg.HostHome
	if s.cfg.ShowHome || home == "" {
		return
	}
	home = filepath.Clean(home)
	// A home that holds the system (/, a top-level folder) is no private folder.
	if home == "/" || filepath.Dir(home) == "/" && home != "/root" || !isDir(home) {
		return
	}
	path := s.cfg.Path
	if path == "" {
		path = os.Getenv("PATH")
	}
	s.home = home
	s.homeShown = shownInHome(home, filepath.Clean(s.cfg.DataDir), path, s.cfg.HomeAllow)
}

// New checks whether bubblewrap works and returns the sandbox. With mode
// "bwrap" it fails when bubblewrap cannot run.
func New(cfg Config) (*Sandbox, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = ModeAuto
	}
	s := &Sandbox{cfg: cfg}
	s.hideHome()
	switch mode {
	case ModeOff:
		s.reason = "turned off (ACORN_SANDBOX=off)"
		return s, nil
	case ModeAuto, ModeBwrap:
	default:
		return nil, fmt.Errorf("ACORN_SANDBOX must be auto, bwrap or off, not %q", cfg.Mode)
	}
	path, err := exec.LookPath("bwrap")
	if err == nil {
		err = probe(path, s)
	} else {
		err = fmt.Errorf("bubblewrap (bwrap) is not installed; install it with: sudo apt-get install bubblewrap")
	}
	if err != nil {
		if mode == ModeBwrap {
			return nil, fmt.Errorf("the bot sandbox cannot start: %w", err)
		}
		s.reason = err.Error()
		cfg.Log.Warn("sandbox: bots run WITHOUT a sandbox; they can read the Acorn data folder", "reason", s.reason)
		return s, nil
	}
	s.bwrap, s.active = path, true
	if s.home != "" {
		cfg.Log.Info("sandbox: bots run under bubblewrap", "bwrap", path, "hiddenHome", s.home, "shown", strings.Join(s.homeShown, ":"))
	} else if cfg.ShowHome {
		cfg.Log.Warn("sandbox: bots run under bubblewrap and can read the server user's home folder (ACORN_SANDBOX_HOME=show)", "bwrap", path)
	} else {
		cfg.Log.Info("sandbox: bots run under bubblewrap", "bwrap", path)
	}
	return s, nil
}

// probe runs a trivial command in the sandbox to see that user namespaces
// work (Ubuntu 24.04 restricts them with AppArmor).
func probe(bwrap string, s *Sandbox) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := append(s.baseArgs(), "--", "/bin/true")
	out, err := exec.CommandContext(ctx, bwrap, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "uid map") || strings.Contains(msg, "Permission denied") || strings.Contains(msg, "Operation not permitted") {
			msg += " (user namespaces are blocked; on Ubuntu, run the Acorn installer again: it adds the AppArmor profile that bubblewrap needs)"
		}
		return fmt.Errorf("bubblewrap does not work here: %v: %s", err, msg)
	}
	return nil
}

func (s *Sandbox) baseArgs() []string {
	dataDir := s.cfg.DataDir
	args := []string{
		"--ro-bind", "/", "/",
		"--dev-bind", "/dev", "/dev",
		"--unshare-pid", "--proc", "/proc",
		"--die-with-parent",
		"--tmpfs", "/tmp",
		"--tmpfs", "/var/tmp",
	}
	if run := fmt.Sprintf("/run/user/%d", os.Getuid()); isDir(run) {
		args = append(args, "--tmpfs", run)
	}
	// The home first, then the data folder, which is usually inside it:
	// bwrap makes the mount points in the empty home.
	if s.home != "" {
		args = append(args, "--tmpfs", s.home)
		for _, p := range s.homeShown {
			args = append(args, "--ro-bind", p, p)
		}
	}
	return append(args, "--tmpfs", dataDir)
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Active reports whether commands are wrapped.
func (s *Sandbox) Active() bool { return s != nil && s.active }

// Reason says why the sandbox is off ("" when active).
func (s *Sandbox) Reason() string {
	if s == nil {
		return "not configured"
	}
	return s.reason
}

// Args returns the bwrap arguments (without the command) for a bot whose
// own folder is botDir (read-write).
func (s *Sandbox) Args(botDir string) []string {
	args := s.baseArgs()
	add := func(flag, p string) {
		if p == "" {
			return
		}
		_ = os.MkdirAll(p, 0o755)
		args = append(args, flag, p, p)
	}
	// Parents first: bwrap creates mount points in the tmpfs.
	add("--bind", botDir)
	for _, p := range s.cfg.ReadWrite {
		add("--bind", p)
	}
	for _, p := range s.cfg.ReadOnly {
		add("--ro-bind", p)
	}
	if home := s.cfg.AgentHome; home != "" {
		for _, rel := range s.cfg.AgentShared {
			p := filepath.Join(home, rel)
			if _, err := os.Stat(p); err == nil {
				args = append(args, "--bind", p, p)
			}
		}
		for _, rel := range s.cfg.AgentPrivate {
			if src, dst, ok := s.private(botDir, rel); ok {
				args = append(args, "--bind", src, dst)
			}
		}
	}
	return args
}

// private prepares the bot's own copy of an agent session folder or file and
// returns the bind (src = the bot's copy, dst = the path in the agent home).
// It only applies to agents that exist in the agent home.
func (s *Sandbox) private(botDir, rel string) (src, dst string, ok bool) {
	isFolder := strings.HasSuffix(rel, "/")
	rel = strings.TrimSuffix(rel, "/")
	top := strings.SplitN(rel, "/", 2)[0]
	if !isDir(filepath.Join(s.cfg.AgentHome, top)) {
		return "", "", false
	}
	dst = filepath.Join(s.cfg.AgentHome, rel)
	src = filepath.Join(botDir, "agent-private", rel)
	if isFolder {
		fresh := !isDir(src)
		if os.MkdirAll(src, 0o700) != nil || os.MkdirAll(dst, 0o700) != nil {
			return "", "", false
		}
		if fresh && rel == ".claude/projects" {
			s.migrateClaudeProjects(botDir, dst, src)
		}
		return src, dst, true
	}
	if os.MkdirAll(filepath.Dir(src), 0o700) != nil || os.MkdirAll(filepath.Dir(dst), 0o700) != nil {
		return "", "", false
	}
	for _, p := range []string{src, dst} {
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_RDONLY, 0o600); err == nil {
			f.Close()
		} else {
			return "", "", false
		}
	}
	return src, dst, true
}

// migrateClaudeProjects copies a bot's existing Claude sessions (from before
// sessions were private) so they can still be resumed. Claude names a
// project folder after its working directory with every non-alphanumeric
// character replaced by "-".
func (s *Sandbox) migrateClaudeProjects(botDir, shared, private string) {
	prefix := claudeProjectName(botDir)
	entries, err := os.ReadDir(shared)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			if err := copyTree(filepath.Join(shared, e.Name()), filepath.Join(private, e.Name())); err != nil {
				s.cfg.Log.Warn("sandbox: could not copy Claude sessions", "bot", botDir, "err", err)
			}
		}
	}
}

func claudeProjectName(dir string) string {
	b := []byte(filepath.Clean(dir))
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b[i] = '-'
		}
	}
	return string(b)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
}

// For returns the wrap function for a bot (nil when the sandbox is off).
func (s *Sandbox) For(botDir string) runtime.WrapFunc {
	if !s.Active() {
		return nil
	}
	botDir = filepath.Clean(botDir)
	bwrap := s.bwrap
	return func(path string, args []string) (string, []string) {
		a := s.Args(botDir)
		a = append(a, "--", path)
		return bwrap, append(a, args...)
	}
}
