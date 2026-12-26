package agents

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// install is what is on disk for an installed agent
// (<dataDir>/<id>/install.json).
type install struct {
	ID          string            `json:"id"`
	Version     string            `json:"version"`
	Type        string            `json:"type"` // npx|binary|uvx
	Command     string            `json:"command"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	InstalledAt time.Time         `json:"installedAt"`
}

const manifestName = "install.json"

func (s *Service) agentDir(id string) string { return filepath.Join(s.cfg.DataDir, id) }

func (s *Service) readInstall(id string) (*install, bool) {
	b, err := os.ReadFile(filepath.Join(s.agentDir(id), manifestName))
	if err != nil {
		return nil, false
	}
	var in install
	if json.Unmarshal(b, &in) != nil {
		return nil, false
	}
	if _, err := os.Stat(in.Command); err != nil {
		return nil, false
	}
	return &in, true
}

func (s *Service) writeInstall(in install) error {
	b, _ := json.MarshalIndent(in, "", "  ")
	// In one step: a bot may open a session with this agent right now.
	path := filepath.Join(s.agentDir(in.ID), manifestName)
	if err := os.WriteFile(path+".new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// installAgent installs one agent into a folder of its own version, next to
// the version that is there, and then points the manifest to it. check (may be
// nil) sees the new version first; when it fails, everything stays as it was.
func (s *Service) installAgent(ctx context.Context, a registryAgent, check func(context.Context, *install) error) (*install, error) {
	if err := os.MkdirAll(s.agentDir(a.ID), 0o755); err != nil {
		return nil, err
	}
	dir, done := s.newVersionDir(a)
	in, err := s.installFiles(ctx, a, dir)
	if err == nil && check != nil {
		err = check(ctx, in)
	}
	if err == nil {
		err = s.writeInstall(*in)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
	}
	done()
	s.prune(a.ID)
	if err != nil {
		return nil, err
	}
	return in, nil
}

// installFiles puts the agent's files into dir. Preference: npx when npm
// exists, then a binary for this platform, then uvx.
func (s *Service) installFiles(ctx context.Context, a registryAgent, dir string) (*install, error) {
	_, npmErr := exec.LookPath("npm")
	bin, hasBin := a.binaryFor()
	switch {
	case a.Distribution.Npx != nil && npmErr == nil:
		return s.installNpm(ctx, a, dir)
	case hasBin:
		return s.installBinary(ctx, a, bin, dir)
	case a.Distribution.Uvx != nil:
		return s.installUv(ctx, a, dir)
	case a.Distribution.Npx != nil:
		return nil, &runtime.Problem{Code: "npm_missing", Message: a.Name + " is installed with npm, and npm is not on this server.", Hint: "Install Node.js (with npm) on the server, then try again."}
	}
	return nil, &runtime.Problem{Code: "no_distribution", Message: a.Name + " has no download for this server (" + strings.Join(platformKeys(), ", ") + ")."}
}

func run(ctx context.Context, env []string, dir string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Dir = dir
	// npm starts programs of its own: they end with it, and one that does not
	// cannot hold up the wait for its output.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		tail := strings.TrimSpace(out.String())
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		return fmt.Errorf("%s %s: %v\n%s", name, strings.Join(args, " "), err, tail)
	}
	return nil
}

// splitPackage turns "@scope/name@1.2.3" into ("@scope/name", "1.2.3").
func splitPackage(spec string) (name, version string) {
	at := strings.LastIndex(spec, "@")
	if at > 0 {
		return spec[:at], spec[at+1:]
	}
	return spec, ""
}

func (s *Service) installNpm(ctx context.Context, a registryAgent, dir string) (*install, error) {
	pkg := a.Distribution.Npx.Package
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	env := acp.BuildEnv(os.Environ())
	if err := run(ctx, env, dir, "npm", "install", "--prefix", dir, "--no-audit", "--no-fund", "--omit=dev", "--loglevel=error", pkg); err != nil {
		return nil, &runtime.Problem{Code: "install_failed", Message: "npm could not install " + pkg + ".", Hint: err.Error()}
	}
	name, _ := splitPackage(pkg)
	binPath, err := npmBin(dir, name)
	if err != nil {
		return nil, &runtime.Problem{Code: "install_failed", Message: err.Error()}
	}
	in := install{ID: a.ID, Version: a.Version, Type: "npx", Command: binPath, Args: a.Distribution.Npx.Args, Env: a.Distribution.Npx.Env, InstalledAt: time.Now().UTC()}
	return &in, nil
}

// npmBin finds the executable of an installed npm package.
func npmBin(prefix, name string) (string, error) {
	pj := filepath.Join(prefix, "node_modules", filepath.FromSlash(name), "package.json")
	b, err := os.ReadFile(pj)
	if err != nil {
		return "", fmt.Errorf("installed package %s not found: %w", name, err)
	}
	var p struct {
		Name string          `json:"name"`
		Bin  json.RawMessage `json:"bin"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return "", err
	}
	short := name[strings.LastIndex(name, "/")+1:]
	var binName string
	var single string
	if json.Unmarshal(p.Bin, &single) == nil && single != "" {
		binName = short
	} else {
		var m map[string]string
		if err := json.Unmarshal(p.Bin, &m); err != nil || len(m) == 0 {
			return "", fmt.Errorf("package %s has no executable", name)
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		binName = keys[0]
		for _, k := range keys {
			if k == short || strings.HasSuffix(short, k) || strings.HasPrefix(k, short) {
				binName = k
				break
			}
		}
	}
	link := filepath.Join(prefix, "node_modules", ".bin", binName)
	if _, err := os.Stat(link); err != nil {
		return "", fmt.Errorf("executable %s of %s not found", binName, name)
	}
	return link, nil
}

func (s *Service) installBinary(ctx context.Context, a registryAgent, t binaryTarget, verDir string) (*install, error) {
	command := filepath.FromSlash(strings.TrimPrefix(t.Cmd, "./"))
	if !filepath.IsLocal(command) {
		return nil, &runtime.Problem{Code: "install_failed", Message: "Bad command path in registry: " + t.Cmd}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if err := os.MkdirAll(filepath.Dir(verDir), 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(verDir), "download-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, archiveName(t.Archive))
	sum, err := s.download(ctx, t.Archive, archive)
	if err != nil {
		return nil, &runtime.Problem{Code: "download_failed", Message: "Could not download " + a.Name + ".", Hint: err.Error()}
	}
	if t.Sha256 != "" && !strings.EqualFold(sum, t.Sha256) {
		return nil, &runtime.Problem{Code: "checksum_mismatch", Message: "The download of " + a.Name + " does not match its checksum.", Hint: fmt.Sprintf("expected %s, got %s", t.Sha256, sum)}
	}
	staging := filepath.Join(tmp, "x")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return nil, err
	}
	if err := extract(ctx, archive, staging, command); err != nil {
		return nil, &runtime.Problem{Code: "install_failed", Message: "Could not unpack " + a.Name + ".", Hint: err.Error()}
	}
	_ = os.RemoveAll(verDir)
	if err := os.Rename(staging, verDir); err != nil {
		return nil, err
	}
	cmdPath := filepath.Join(verDir, command)
	if st, err := os.Stat(cmdPath); err != nil || st.IsDir() {
		return nil, &runtime.Problem{Code: "install_failed", Message: "The archive does not contain " + t.Cmd + "."}
	}
	_ = os.Chmod(cmdPath, 0o755)
	in := install{ID: a.ID, Version: a.Version, Type: "binary", Command: cmdPath, Args: t.Args, Env: t.Env, InstalledAt: time.Now().UTC()}
	return &in, nil
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ' ' || r == ':' {
			return '_'
		}
		return r
	}, s)
}

func archiveName(url string) string {
	base := url[strings.LastIndex(url, "/")+1:]
	if i := strings.IndexAny(base, "?#"); i >= 0 {
		base = base[:i]
	}
	if base == "" {
		base = "download"
	}
	return base
}

func (s *Service) download(ctx context.Context, url, dst string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "acorn-server")
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 2<<30)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// extract unpacks zip with Go and tar.* with the system tar (gz, bz2, xz,
// zst). A file that is not an archive is the executable itself.
func extract(ctx context.Context, archive, dst, command string) error {
	name := strings.ToLower(archive)
	switch {
	case strings.HasSuffix(name, ".zip"):
		return unzip(archive, dst)
	case strings.Contains(name, ".tar") || strings.HasSuffix(name, ".tgz") || strings.HasSuffix(name, ".tbz2"):
		return run(ctx, os.Environ(), dst, "tar", "-xf", archive, "-C", dst, "--no-same-owner")
	}
	target := filepath.Join(dst, command)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	b, err := os.ReadFile(archive)
	if err != nil {
		return err
	}
	return os.WriteFile(target, b, 0o755)
}

func unzip(archive, dst string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	root := filepath.Clean(dst) + string(filepath.Separator)
	for _, f := range zr.File {
		p := filepath.Join(dst, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(filepath.Clean(p)+string(filepath.Separator), root) && filepath.Clean(p) != filepath.Clean(dst) {
			return fmt.Errorf("zip entry escapes target: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := f.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o200)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) installUv(ctx context.Context, a registryAgent, dir string) (*install, error) {
	uv, err := exec.LookPath("uv")
	if err != nil {
		return nil, &runtime.Problem{Code: "uv_missing", Message: a.Name + " is a Python agent installed with uv, and uv is not on this server.", Hint: "Install uv (https://docs.astral.sh/uv/), then try again."}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	binDir := filepath.Join(dir, "bin")
	env := append(acp.BuildEnv(os.Environ()), "UV_TOOL_DIR="+filepath.Join(dir, "uv-tools"), "UV_TOOL_BIN_DIR="+binDir)
	if err := run(ctx, env, dir, uv, "tool", "install", "--force", a.Distribution.Uvx.Package); err != nil {
		return nil, &runtime.Problem{Code: "install_failed", Message: "uv could not install " + a.Distribution.Uvx.Package + ".", Hint: err.Error()}
	}
	entries, _ := os.ReadDir(binDir)
	name, _, _ := strings.Cut(a.Distribution.Uvx.Package, "=")
	name = strings.TrimRight(name, "<>!~")
	var pick string
	for _, e := range entries {
		if pick == "" || e.Name() == name {
			pick = e.Name()
		}
	}
	if pick == "" {
		return nil, &runtime.Problem{Code: "install_failed", Message: "uv installed " + name + " but no executable was found."}
	}
	in := install{ID: a.ID, Version: a.Version, Type: "uvx", Command: filepath.Join(binDir, pick), Args: a.Distribution.Uvx.Args, Env: a.Distribution.Uvx.Env, InstalledAt: time.Now().UTC()}
	return &in, nil
}
