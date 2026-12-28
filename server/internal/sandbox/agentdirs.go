package sandbox

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"acorn/internal/files"
)

const OwnAgents = "agent-private"

type AgentDir struct {
	Dir    string
	SignIn []string
	Env    string
	Lock   string
	Copy   []string
	Read   []string
}

const maxAgentFile = 1 << 20

func (s *Sandbox) prepareAgents(botDir string) {
	if s.cfg.AgentHome == "" {
		return
	}
	s.signIns.pass()
	err := os.MkdirAll(botDir, 0o755)
	var root *os.Root
	if err == nil {
		root, err = os.OpenRoot(botDir)
	}
	if err != nil {
		s.cfg.Log.Warn("sandbox: the bot starts without its agent folders and sign-ins", "bot", botDir, "err", err)
		return
	}
	defer root.Close()
	for _, d := range s.cfg.AgentDirs {
		if !isDir(filepath.Join(s.cfg.AgentHome, d.Dir)) {
			continue
		}
		if err := s.ownAgentDir(root, botDir, d); err != nil {
			s.cfg.Log.Warn("sandbox: prepare the bot's own agent folder", "bot", botDir, "folder", d.Dir, "err", err)
		}
	}
	s.signIns.knows(botDir)
}

func (s *Sandbox) ownAgentDir(root *os.Root, botDir string, d AgentDir) error {
	real, own := filepath.Join(s.cfg.AgentHome, d.Dir), filepath.Join(OwnAgents, d.Dir)
	if err := root.MkdirAll(own, 0o700); err != nil {
		return err
	}
	if d.Dir == ".claude" {
		if _, err := root.Stat(filepath.Join(own, "projects")); errors.Is(err, os.ErrNotExist) {
			s.migrateClaude(root, botDir, own, filepath.Join(real, "projects"))
		}
	}
	errs := []error{s.signIns.unlink(root, d)}
	for _, f := range d.SignIn {
		errs = append(errs, s.signIns.link(root, d, f))
	}
	for _, f := range d.Copy {
		errs = append(errs, copyNewer(root, filepath.Join(own, f), filepath.Join(real, f)))
	}
	for _, f := range d.Read {
		target := ""
		if exists(filepath.Join(real, f)) {
			target = realPath(filepath.Join(real, f))
		}
		errs = append(errs, pointTo(root, filepath.Join(own, f), target))
	}
	if isDir(filepath.Join(botDir, "home")) {
		errs = append(errs, homeLink(root, d.Dir, real))
	}
	return errors.Join(errs...)
}

func HomeLink(dir string) string {
	up := strings.Repeat("../", strings.Count(filepath.Clean(dir), "/")+1)
	return up + filepath.Join(OwnAgents, dir)
}

func homeLink(root *os.Root, dir, real string) error {
	link := filepath.Join("home", dir)
	switch t, err := root.Readlink(link); {
	case err == nil && t != real:
		return nil
	case err == nil:
		if err := root.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil
	}
	if err := root.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	if err := root.Symlink(HomeLink(dir), link); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func pointTo(root *os.Root, path, target string) error {
	cur, err := root.Readlink(path)
	if err == nil && cur == target {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		if err := root.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if target == "" {
		return nil
	}
	if err := root.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := root.Symlink(target, path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func copyNewer(root *os.Root, own, real string) error {
	fi, err := os.Stat(real)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxAgentFile {
		return nil
	}
	have, err := root.Lstat(own)
	if err == nil && have.Mode().IsRegular() && !have.ModTime().Before(fi.ModTime()) {
		return nil
	}
	b, err := os.ReadFile(real)
	if err != nil {
		return err
	}
	if err := root.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		return err
	}
	return ReplaceFile(root, own, b, fi)
}

func ReplaceFile(root *os.Root, rel string, b []byte, fi fs.FileInfo) error {
	tmp := filepath.Join(filepath.Dir(rel), ".acorn-"+randomName())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err == nil {
		err = root.Chtimes(tmp, fi.ModTime(), fi.ModTime())
	}
	if err == nil {
		if cur, e := root.Lstat(rel); e == nil && cur.IsDir() {
			err = files.RemoveTreeIn(root, rel)
		}
	}
	if err == nil {
		err = root.Rename(tmp, rel)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}

func ReadPlain(root *os.Root, rel string) ([]byte, fs.FileInfo, error) {
	before, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > maxAgentFile {
		return nil, nil, errNotPlain
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(before, fi) {
		return nil, nil, errChanged
	}
	b, err := io.ReadAll(io.LimitReader(f, maxAgentFile+1))
	if err == nil && len(b) > maxAgentFile {
		err = errNotPlain
	}
	return b, fi, err
}

var (
	errNotPlain = errors.New("not a plain small file")
	errChanged  = errors.New("the file was replaced while it was read")
)

func (s *Sandbox) migrateClaude(root *os.Root, botDir, own, projects string) {
	entries, err := os.ReadDir(projects)
	if err != nil {
		return
	}
	for _, e := range entries {
		home := claudeProjectName(filepath.Join(botDir, "home"))
		if !e.IsDir() || e.Name() != claudeProjectName(botDir) && e.Name() != home && !strings.HasPrefix(e.Name(), home+"-") {
			continue
		}
		err := filepath.WalkDir(filepath.Join(projects, e.Name()), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(projects, p)
			dst := filepath.Join(own, "projects", rel)
			if d.IsDir() {
				return root.MkdirAll(dst, 0o700)
			}
			if !d.Type().IsRegular() {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return root.WriteFile(dst, b, 0o600)
		})
		if err != nil {
			s.cfg.Log.Warn("sandbox: could not copy Claude sessions", "bot", botDir, "err", err)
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

func (s *Sandbox) agentReads() (dirs, plain []string) {
	if s.cfg.AgentHome == "" {
		return nil, nil
	}
	for _, d := range s.cfg.AgentDirs {
		for _, f := range d.Read {
			p := realPath(filepath.Join(s.cfg.AgentHome, d.Dir, f))
			if fi, err := os.Stat(p); err != nil || inside(p, realPath(s.cfg.DataDir)) || inside(realPath(s.cfg.DataDir), p) {
				continue
			} else if fi.IsDir() {
				dirs = append(dirs, p)
			} else if fi.Mode().IsRegular() {
				plain = append(plain, p)
			}
		}
	}
	return dirs, plain
}

func (s *Sandbox) shownAgentDirs() []string {
	if s.cfg.AgentHome == "" {
		return nil
	}
	var out []string
	for _, d := range s.cfg.AgentDirs {
		p := realPath(filepath.Join(s.cfg.AgentHome, d.Dir))
		if isDir(p) && !(s.home != "" && inside(p, realPath(s.home))) && !inside(p, realPath(s.cfg.DataDir)) {
			out = append(out, p)
		}
	}
	return out
}

func (s *Sandbox) agentArgs() []string {
	if s.cfg.AgentHome == "" {
		return nil
	}
	var args []string
	for _, p := range s.shownAgentDirs() {
		args = append(args, "--tmpfs", p)
	}
	if fi, err := os.Lstat(SignInDir(s.cfg.DataDir)); err == nil && fi.IsDir() {
		dir := SignInDir(s.cfg.DataDir)
		args = append(args, "--bind", dir, dir)
	}
	dirs, plain := s.agentReads()
	for _, p := range append(dirs, plain...) {
		args = append(args, "--ro-bind-try", p, p)
	}
	for _, d := range s.cfg.AgentDirs {
		if d.Env != "" && isDir(filepath.Join(s.cfg.AgentHome, d.Dir)) {
			args = append(args, "--setenv", d.Env, filepath.Join(SignInDir(s.cfg.DataDir), d.Dir))
		}
	}
	return args
}
