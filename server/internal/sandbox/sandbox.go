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

type Mode string

const (
	ModeAuto     Mode = "auto"
	ModeBwrap    Mode = "bwrap"
	ModeSeatbelt Mode = "seatbelt"
	ModeOff      Mode = "off"
)

type Config struct {
	Mode       Mode
	DataDir    string
	ReadOnly   []string
	ReadWrite  []string
	AgentHome  string
	AgentDirs  []AgentDir
	HostHome   string
	ShowHome   bool
	HomeAllow  []string
	ShowDocker bool
	Path       string
	Helper     string
	Log        *slog.Logger
}

type Sandbox struct {
	cfg       Config
	kind      Mode
	bwrap     string
	reason    string
	missing   bool
	netErr    error
	home      string
	homeShown []string
	userTemp  []string
	devBin    string
	newBot    sync.Mutex
	signIns   *signIns
}

var toolRootsWithoutCredentials = []string{
	".nvm", ".volta", ".fnm", ".local/share/fnm", ".bun", ".deno", ".npm-global", ".local/share/pnpm",
	".cargo/bin", ".rustup", "go/bin", ".pyenv", ".asdf", ".local/share/mise", ".rbenv", ".sdkman",
	".local/share/acorn",
	".local/bin", ".local/lib", ".local/share/claude", ".nix-profile", ".linuxbrew",
}

var macToolRootsWithoutCredentials = []string{"Library/pnpm", "Library/Python", "Library/Application Support/fnm"}

func inside(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

func shownInHome(home, dataDir, path string, allow []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		if !inside(p, home) || p == home || inside(p, dataDir) || inside(dataDir, p) || seen[p] {
			return
		}
		if _, err := os.Stat(p); err != nil {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	roots := toolRootsWithoutCredentials
	if goruntime.GOOS == "darwin" {
		roots = append(append([]string{}, roots...), macToolRootsWithoutCredentials...)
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
		if dir == "" || !filepath.IsAbs(dir) || !inside(filepath.Clean(dir), home) || filepath.Base(filepath.Clean(dir)) != "bin" {
			continue
		}
		add(dir)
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

func (s *Sandbox) hideHome() {
	home := s.cfg.HostHome
	if s.cfg.ShowHome || home == "" {
		return
	}
	home = filepath.Clean(home)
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

func containerSockets() []string {
	list := []string{"/run/docker.sock", "/run/podman/podman.sock", "/run/containerd/containerd.sock", "/run/crio/crio.sock",
		"/var/snap/lxd/common/lxd/unix.socket", "/var/lib/lxd/unix.socket", "/var/lib/incus/unix.socket", "/run/incus/unix.socket"}
	if p, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		list = append(list, p)
	}
	return list
}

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

func (s *Sandbox) Kind() Mode { return s.kind }

func (s *Sandbox) Active() bool { return s.kind != ModeOff }

func (s *Sandbox) Reason() string { return s.reason }

func (s *Sandbox) Missing() bool { return s.missing }

var ownFolders = []string{"home", "bin", "aside", OwnAgents}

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
