// Package sandbox runs bot processes under bubblewrap (D13) on Linux and under
// Seatbelt on macOS (seatbelt.go). What follows is about bubblewrap.
//
// The whole file system is read-only inside the sandbox. The HOME of the
// user who runs the server is hidden behind an empty tmpfs, so a bot cannot
// read that user's SSH keys, tokens or other projects; only the folders that
// hold programs (Node, the agent programs, folders on PATH) are bound back,
// read-only (see HostHome). The Acorn data
// folder (master.key, acorn.db, other bots) is hidden behind an empty tmpfs;
// only what the bot needs is bound back: its home, bin and agent folders
// (read-write), the shared folder (read-write), the agents install folder and
// the Acorn bin folder (read-only). /tmp, /var/tmp and the user's runtime
// folder (/run/user/UID, with the session bus) are private tmpfs. A bot has
// its own folders for the agent programs (~/.claude, ~/.codex, ...) and shares
// only the sign-in with the user and the other bots (agentdirs.go, signin.go).
// The network stays on unless the user limits it for a bot
// (net.go). Bots install user-level tools into their own HOME.
//
// Mode (ACORN_SANDBOX): "auto" (default) uses the sandbox of the system when
// it works and falls back to no sandbox with a logged reason; "bwrap" and
// "seatbelt" require that one; "off" never uses one.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/runtime"
)

// Mode is a sandbox to use.
type Mode string

// Modes.
const (
	ModeAuto     Mode = "auto" // the one of this system; no sandbox when it does not work
	ModeBwrap    Mode = "bwrap"
	ModeSeatbelt Mode = "seatbelt"
	ModeOff      Mode = "off"
)

// Config describes the folders of one data dir.
type Config struct {
	Mode    Mode   // "" = auto
	DataDir string // hidden as a whole
	// ReadOnly are folders inside DataDir bound back read-only (agents
	// install folder, Acorn bin folder).
	ReadOnly []string
	// ReadWrite are folders inside DataDir every bot may write (shared).
	ReadWrite []string
	// AgentHome is the HOME agents sign in with. No bot can write in it;
	// AgentDirs says what bots get of its folders (agentdirs.go).
	AgentHome string
	AgentDirs []AgentDir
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
	// ShowDocker leaves the sockets of Docker and the like
	// (ACORN_SANDBOX_DOCKER=show).
	ShowDocker bool
	// Path is the PATH to look for programs in (default: the server's).
	Path string
	// Helper is the acorn program as a bot sees it (net.go).
	Helper string
	Log    *slog.Logger
}

// Sandbox wraps commands for bots.
type Sandbox struct {
	cfg    Config
	kind   Mode   // what bots run under, never ModeAuto
	bwrap  string // the program, with ModeBwrap
	reason string
	// missing: bubblewrap is not installed.
	missing bool
	netErr  error // why the network cannot be cut off
	// home is the folder hidden from bots ("" = none); homeShown are the
	// paths inside it that stay readable, parents before children.
	home      string
	homeShown []string
	// Seatbelt only: the user's temporary folders and the developer tools.
	userTemp []string
	devBin   string
	newBot   sync.Mutex // while the folders of a new bot are made
	signIns  *signIns
}

// toolRoots are folders in a HOME where programs and their libraries live:
// version managers and user-level installs. They hold no credentials.
var toolRoots = []string{
	".nvm", ".volta", ".fnm", ".local/share/fnm", ".bun", ".deno", ".npm-global", ".local/share/pnpm",
	".cargo/bin", ".rustup", "go/bin", ".pyenv", ".asdf", ".local/share/mise", ".rbenv", ".sdkman",
	".local/share/acorn", // Node.js from the installer
	".local/bin", ".local/lib", ".local/share/claude", ".nix-profile", ".linuxbrew",
}

// macToolRoots are those that only macOS has.
var macToolRoots = []string{"Library/pnpm", "Library/Python", "Library/Application Support/fnm"}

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
	roots := toolRoots
	if goruntime.GOOS == "darwin" {
		roots = append(append([]string{}, roots...), macToolRoots...)
	}
	for _, rel := range roots {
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
	slices.Sort(out)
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
	mode := Mode(strings.ToLower(strings.TrimSpace(string(cfg.Mode))))
	if mode == "" {
		mode = ModeAuto
	}
	s := &Sandbox{cfg: cfg, kind: ModeOff, signIns: newSignIns(cfg)}
	s.hideHome()
	want := mode
	switch mode {
	case ModeOff:
		s.reason = "turned off (ACORN_SANDBOX=off)"
		return s, nil
	case ModeAuto:
		if want = ModeBwrap; goruntime.GOOS == "darwin" {
			want = ModeSeatbelt
		}
	case ModeBwrap, ModeSeatbelt:
	default:
		return nil, fmt.Errorf("ACORN_SANDBOX must be auto, bwrap, seatbelt or off, not %q", cfg.Mode)
	}
	var err error
	if want == ModeSeatbelt {
		s.userTemp, s.devBin = userTempDirs(), developerBin()
		err = probeSeatbelt(s)
	} else if s.bwrap, err = exec.LookPath("bwrap"); err == nil {
		err = probe(s)
	} else {
		s.missing = true
		err = fmt.Errorf("bubblewrap (bwrap) is not installed; install it with: sudo apt-get install bubblewrap")
	}
	if err != nil {
		if mode != ModeAuto {
			return nil, fmt.Errorf("the bot sandbox cannot start: %w", err)
		}
		s.reason = err.Error()
		cfg.Log.Warn("sandbox: bots run WITHOUT a sandbox; they can read the Acorn data folder", "reason", s.reason)
		return s, nil
	}
	s.kind = want
	if want == ModeBwrap {
		if s.netErr = probeNet(s); s.netErr != nil {
			cfg.Log.Warn("sandbox: the internet of a bot cannot be limited for its commands", "reason", s.netErr)
		}
	}
	if want == ModeSeatbelt {
		cfg.Log.Info("sandbox: bots run under Seatbelt", "homesHidden", !cfg.ShowHome, "shown", strings.Join(s.homeShown, ":"))
	} else if s.home != "" {
		cfg.Log.Info("sandbox: bots run under bubblewrap", "bwrap", s.bwrap, "hiddenHome", s.home, "shown", strings.Join(s.homeShown, ":"))
	} else if cfg.ShowHome {
		cfg.Log.Warn("sandbox: bots run under bubblewrap and can read the server user's home folder (ACORN_SANDBOX_HOME=show)", "bwrap", s.bwrap)
	} else {
		cfg.Log.Info("sandbox: bots run under bubblewrap", "bwrap", s.bwrap)
	}
	return s, nil
}

// probe runs a trivial command in the sandbox to see that user namespaces
// work (Ubuntu 24.04 restricts them with AppArmor).
func probe(s *Sandbox) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := append(s.baseArgs(), "--", "/bin/true")
	out, err := exec.CommandContext(ctx, s.bwrap, args...).CombinedOutput()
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
	if !s.cfg.ShowDocker {
		args = append(args, hideSockets(containerSockets())...)
	}
	return append(args, "--tmpfs", dataDir)
}

// containerSockets are where programs that run containers listen. Who may
// talk to them is root on this machine, and a read-only view of the disk does
// not stop that.
func containerSockets() []string {
	list := []string{"/run/docker.sock", "/run/podman/podman.sock", "/run/containerd/containerd.sock", "/run/crio/crio.sock",
		"/var/snap/lxd/common/lxd/unix.socket", "/var/lib/lxd/unix.socket", "/var/lib/incus/unix.socket", "/run/incus/unix.socket"}
	if p, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		list = append(list, p)
	}
	return list
}

// hideSockets puts an empty file over each socket that is there.
func hideSockets(list []string) []string {
	var args []string
	seen := map[string]bool{}
	for _, p := range list {
		real, err := filepath.EvalSymlinks(p)
		if err != nil || seen[real] {
			continue
		}
		seen[real] = true
		args = append(args, "--ro-bind", "/dev/null", real)
	}
	return args
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Kind is what bots run under: ModeBwrap, ModeSeatbelt or ModeOff.
func (s *Sandbox) Kind() Mode { return s.kind }

// Active reports whether commands are wrapped.
func (s *Sandbox) Active() bool { return s.kind != ModeOff }

// Reason says why the sandbox is off ("" when active).
func (s *Sandbox) Reason() string { return s.reason }

// Missing says that there is no sandbox because bubblewrap is not installed.
func (s *Sandbox) Missing() bool { return s.missing }

// ownFolders are the parts of a bot's folder that it may write. The folder as
// a whole is not open: a bot that can put a link in the place of one of them
// chooses what the next process, or the server, opens.
var ownFolders = []string{"home", "bin", "aside", OwnAgents}

// ownParts are those that a bot has, by name. A link is refused: a bot that
// ever ran without this sandbox can have put it there, and the sandbox would
// follow it on the host.
func (s *Sandbox) ownParts(botDir string) (folders, refused []string) {
	for _, rel := range ownFolders {
		p := filepath.Join(botDir, rel)
		fi, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err == nil && fi.IsDir():
			folders = append(folders, p)
		default:
			s.cfg.Log.Error("sandbox: a part of a bot's folder is no folder, so the bot cannot use it", "path", p, "err", err)
			refused = append(refused, p)
		}
	}
	return folders, refused
}

// Args returns the bwrap arguments (without the command) for a bot whose
// own folder is botDir.
func (s *Sandbox) Args(botDir string) []string {
	s.prepareAgents(botDir)
	args := s.baseArgs()
	add := func(flag, p string) {
		if p == "" {
			return
		}
		_ = os.MkdirAll(p, 0o755)
		args = append(args, flag, p, p)
	}
	own, refused := s.ownParts(botDir)
	for _, p := range own {
		args = append(args, "--bind", p, p)
	}
	for _, p := range refused {
		args = append(args, "--tmpfs", p)
	}
	for _, p := range s.cfg.ReadWrite {
		add("--bind", p)
	}
	for _, p := range s.cfg.ReadOnly {
		add("--ro-bind", p)
	}
	return append(args, s.agentArgs()...)
}

// For returns the wrap function for a bot (nil when the sandbox is off).
func (s *Sandbox) For(botDir string) runtime.WrapFunc {
	if !s.Active() {
		return nil
	}
	botDir = filepath.Clean(botDir)
	if s.kind == ModeSeatbelt {
		return func(path string, args []string) (string, []string) {
			return s.seatbeltCommand(botDir, nil, path, args)
		}
	}
	return func(path string, args []string) (string, []string) {
		a := s.Args(botDir)
		a = append(a, "--", path)
		return s.bwrap, append(a, args...)
	}
}
