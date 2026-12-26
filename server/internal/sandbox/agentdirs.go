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

// Agent programs keep their sign-in in the same folder as the settings, hooks,
// plugins and instructions they load (~/.claude, ~/.codex, ...). The user's own
// programs load those outside of any sandbox, so a bot that can write there
// runs what it likes as the user. That is why no bot can write in the real
// folders at all: a bot has a folder of its own for each of them, under
// <botDir>/agent-private, and its home points there.
//
// What comes in from the real folder is a list of what is known, not a list of
// what is dangerous. An entry that a new version of an agent invents stays in
// the bot's own folder, whatever it does. A list of what to forbid cannot work
// with bubblewrap either: to cover an entry that does not exist yet, it has to
// make that entry in the real folder.

// OwnAgents is the folder in a bot's folder with its own agent folders.
const OwnAgents = "agent-private"

// AgentDir is a folder of an agent program. The lists are entries in it.
type AgentDir struct {
	Dir string // relative to the agent home, e.g. ".codex"
	// SignIn are the files with the sign-in, which programs renew. All bots
	// share them, through the folder of signin.go. "x/" means every JSON file
	// in the folder x.
	SignIn []string
	// Env names the variable that moves the sign-in files of this agent into
	// another folder. It matters for a program that replaces its file: the
	// link that stands there in the bot's folder would be gone.
	Env string
	// Lock is a folder in it that the program makes while it renews the
	// sign-in, so that no other does the same.
	Lock string
	// Copy are files with settings that the program also writes itself. The
	// bot has a copy, and a new one when the real file changes.
	Copy []string
	// Read are files and folders the bot may only read.
	Read []string
}

// maxAgentFile is the largest file that is copied for a bot.
const maxAgentFile = 1 << 20

// prepareAgents makes the bot's own agent folders. The bot can write in its
// folder, so nothing here follows a link out of it (os.Root).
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

// ownAgentDir makes <botDir>/agent-private/<dir> and points <home>/<dir> to it.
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

// HomeLink is where <home>/<dir> of a bot leads to.
func HomeLink(dir string) string {
	up := strings.Repeat("../", strings.Count(filepath.Clean(dir), "/")+1)
	return up + filepath.Join(OwnAgents, dir)
}

// homeLink replaces the link to the real folder, which is there from before
// bots had their own (or from a time without a sandbox). What the bot keeps in
// that place itself stays.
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
		return nil // no link
	}
	if err := root.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	if err := root.Symlink(HomeLink(dir), link); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// pointTo makes path a link to target, or removes the link when target is "".
// What is there and is no link belongs to the bot and stays.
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

// copyNewer copies the real file when the bot has no copy or when the real one
// changed since. A copy keeps the time of its original for that.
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

// ReplaceFile puts a new file in the place of rel, with the time of fi.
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

// ReadPlain reads a file that a bot can put something else in the place of: a
// link, a pipe that never ends, a huge file.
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
	// errChanged: a program put a new file there in the same moment. That one
	// is as good as the one before, and the next try reads it.
	errChanged = errors.New("the file was replaced while it was read")
)

// migrateClaude copies a bot's Claude sessions from before sessions were
// private, so they can still be resumed. Claude names a project folder after
// its working directory (claudeProjectName).
func (s *Sandbox) migrateClaude(root *os.Root, botDir, own, projects string) {
	entries, err := os.ReadDir(projects)
	if err != nil {
		return
	}
	for _, e := range entries {
		// The end of the name counts: "ann" is also the start of "anna".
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

// claudeProjectName is how Claude writes a path: every character that is no
// letter and no digit becomes "-".
func claudeProjectName(dir string) string {
	b := []byte(filepath.Clean(dir))
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b[i] = '-'
		}
	}
	return string(b)
}

// agentReads lists the real paths that bots may read, by kind.
func (s *Sandbox) agentReads() (dirs, plain []string) {
	if s.cfg.AgentHome == "" {
		return nil, nil
	}
	for _, d := range s.cfg.AgentDirs {
		for _, f := range d.Read {
			p := realPath(filepath.Join(s.cfg.AgentHome, d.Dir, f))
			// A link into the data folder would open what is hidden there.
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

// shownAgentDirs are the real agent folders that no hidden folder covers: with
// ACORN_SANDBOX_HOME=show, or when the agent home is outside of the home.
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

// agentArgs are the arguments of bubblewrap for all of this.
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
