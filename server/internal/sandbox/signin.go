package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/internal/files"
)

func SignInDir(dataDir string) string { return filepath.Join(dataDir, "agent-signin") }

const nonBlock = syscall.O_NONBLOCK | syscall.O_NOFOLLOW

func randomName() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type stamp struct {
	mod  time.Time
	size int64
	mode fs.FileMode
}

func stampOf(fi fs.FileInfo) stamp { return stamp{fi.ModTime(), fi.Size(), fi.Mode()} }

const (
	realSide = iota
	sharedSide
)

type signIns struct {
	home  string
	store string
	dirs  []AgentDir
	log   *slog.Logger

	mu     sync.Mutex
	swept  bool
	seen   map[string][2]stamp
	locks  map[string][2]fs.FileInfo
	bots   map[string]bool
	faults map[string]bool
}

func newSignIns(cfg Config) *signIns {
	return &signIns{home: cfg.AgentHome, store: SignInDir(cfg.DataDir), dirs: cfg.AgentDirs, log: cfg.Log,
		seen: map[string][2]stamp{}, locks: map[string][2]fs.FileInfo{}, bots: map[string]bool{}, faults: map[string]bool{}}
}

func (i *signIns) report(msg, about string, err error) {
	key := msg + ": " + about
	if err == nil {
		delete(i.faults, key)
	} else if !i.faults[key] {
		i.faults[key] = true
		i.log.Warn("sandbox: "+msg, "file", about, "err", err)
	}
}

func (s *Sandbox) RunSignIns(ctx context.Context) {
	if !s.Active() || s.cfg.AgentHome == "" {
		return
	}
	i := s.signIns
	changed := make(chan struct{}, 1)
	watch := watchNames(ctx, changed, i.names())
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		i.pass()
		i.adoptAll()
		watch(i.folders())
		select {
		case <-ctx.Done():
			i.unlock()
			return
		case <-tick.C:
		case <-changed:
		}
	}
}

func (i *signIns) names() func(string) bool {
	known := map[string]bool{}
	for _, d := range i.dirs {
		for _, f := range d.SignIn {
			if !strings.HasSuffix(f, "/") {
				known[filepath.Base(f)] = true
			}
		}
		if d.Lock != "" {
			known[d.Lock] = true
		}
	}
	return func(n string) bool { return known[n] }
}

func (i *signIns) folders() []string {
	var out []string
	for _, d := range i.dirs {
		for _, f := range d.SignIn {
			for _, base := range []string{i.home, i.store} {
				if p := filepath.Join(base, d.folder(f)); isDir(p) {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

func (d AgentDir) folder(f string) string {
	if strings.HasSuffix(f, "/") {
		return filepath.Join(d.Dir, f)
	}
	return filepath.Dir(filepath.Join(d.Dir, f))
}

func (i *signIns) pass() {
	i.mu.Lock()
	defer i.mu.Unlock()
	root, err := openStore(i.store)
	i.report("open the folder with the agents' sign-ins", i.store, err)
	if err != nil {
		return
	}
	defer root.Close()
	if !i.swept {
		err := i.sweep(root)
		i.report("remove what is no longer shared", i.store, err)
		i.swept = err == nil
	}
	for _, d := range i.dirs {
		if !isDir(filepath.Join(i.home, d.Dir)) {
			continue
		}
		i.syncFiles(root, d)
		i.mirrorLockAfterFiles(root, d)
	}
}

func (i *signIns) syncFiles(root *os.Root, d AgentDir) {
	for _, f := range d.SignIn {
		dir := d.folder(f)
		err := plainDir(root, dir)
		i.report("make the folder for a sign-in", dir, err)
		if err != nil {
			continue
		}
		for _, rel := range i.files(d, f) {
			i.report("bring a sign-in in step", rel, i.step(root, rel))
		}
	}
}

func (i *signIns) mirrorLockAfterFiles(root *os.Root, d AgentDir) {
	if d.Lock != "" {
		i.report("carry over a lock", filepath.Join(d.Dir, d.Lock), i.mirrorLock(root, d))
	}
}

func openStore(dir string) (*os.Root, error) {
	fi, err := os.Lstat(dir)
	if err == nil && !fi.IsDir() {
		if err := os.Remove(dir); err != nil {
			return nil, err
		}
	} else if err == nil && fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

func (i *signIns) sweep(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(rel string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return root.Chmod(rel, 0o700)
		}
		for _, d := range i.dirs {
			for _, f := range d.SignIn {
				if rel == filepath.Join(d.Dir, f) || strings.HasSuffix(f, "/") && filepath.Dir(rel) == d.folder(f) {
					return nil
				}
			}
		}
		return root.Remove(rel)
	})
}

func (i *signIns) files(d AgentDir, f string) []string {
	if !strings.HasSuffix(f, "/") {
		return []string{filepath.Join(d.Dir, f)}
	}
	dir := d.folder(f)
	var out []string
	entries, _ := os.ReadDir(filepath.Join(i.home, dir))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	for rel := range i.seen {
		if filepath.Dir(rel) == dir && !exists(filepath.Join(i.home, rel)) {
			out = append(out, rel)
		}
	}
	return out
}

func plainDir(root *os.Root, dir string) error {
	at := ""
	for _, part := range strings.Split(filepath.Clean(dir), string(filepath.Separator)) {
		at = filepath.Join(at, part)
		fi, err := root.Lstat(at)
		if err == nil && fi.IsDir() {
			if fi.Mode().Perm() != 0o700 {
				if err := root.Chmod(at, 0o700); err != nil {
					return err
				}
			}
			continue
		}
		if err == nil {
			if err := root.Remove(at); err != nil {
				return err
			}
		}
		if err := root.Mkdir(at, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

func (i *signIns) step(root *os.Root, rel string) error {
	path := filepath.Join(i.home, rel)
	real, err := os.Stat(path)
	if err != nil || !real.Mode().IsRegular() || real.Size() > maxAgentFile {
		delete(i.seen, rel)
		return files.RemoveTreeIn(root, rel)
	}
	seen, known := i.seen[rel]
	shared, serr := root.Lstat(rel)
	if known && serr == nil && seen == [2]stamp{stampOf(real), stampOf(shared)} {
		return nil
	}
	cur, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	newer := serr == nil && shared.ModTime().After(real.ModTime()) && !shared.ModTime().After(time.Now())
	theirs := serr == nil && (!known && newer || known && seen[sharedSide] != stampOf(shared) && (seen[realSide] == stampOf(real) || newer))
	if theirs {
		b, fi, err := ReadPlain(root, rel)
		if err == nil && bytes.Equal(b, forBots(cur)) {
			i.seen[rel] = [2]stamp{stampOf(real), stampOf(fi)}
			return nil
		}
		if errors.Is(err, errChanged) {
			return err
		}
		var good []byte
		all := false
		if err == nil {
			good, all = renewal(cur, b)
		}
		if good == nil {
			i.log.Warn("sandbox: a sign-in file from a bot is not usable; the real one stands", "file", rel)
		} else {
			if !bytes.Equal(good, cur) {
				if real, err = writeReal(path, good); err != nil {
					return err
				}
				i.log.Info("sandbox: a bot renewed a sign-in", "file", rel)
			}
			if all {
				i.seen[rel] = [2]stamp{stampOf(real), stampOf(fi)}
				return nil
			}
			cur = good
		}
	}
	if err := ReplaceFile(root, rel, forBots(cur), real); err != nil {
		return err
	}
	fi, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	i.seen[rel] = [2]stamp{stampOf(real), stampOf(fi)}
	return nil
}

func writeReal(path string, b []byte) (fs.FileInfo, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".acorn-")
	if err != nil {
		return nil, err
	}
	_, err = f.Write(b)
	fi, serr := f.Stat()
	if err = errors.Join(err, serr, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return nil, err
	}
	return fi, nil
}

const lockAge = 30 * time.Second

func (i *signIns) mirrorLock(store *os.Root, d AgentDir) error {
	real, err := os.OpenRoot(filepath.Join(i.home, d.Dir))
	if err != nil {
		return err
	}
	defer real.Close()
	shared, err := store.OpenRoot(d.Dir)
	if err != nil {
		return err
	}
	defer shared.Close()
	sides, key := [2]*os.Root{real, shared}, filepath.Join(d.Dir, d.Lock)
	made := i.locks[key]
	var held [2]bool
	for n, side := range sides {
		fi, err := side.Lstat(d.Lock)
		held[n] = err == nil && fi.IsDir() && time.Since(fi.ModTime()).Abs() < lockAge &&
			(made[n] == nil || !os.SameFile(fi, made[n]))
	}
	for n, side := range sides {
		switch other := held[1-n]; {
		case other && made[n] == nil:
			if side.Mkdir(d.Lock, 0o700) == nil {
				made[n], _ = side.Lstat(d.Lock)
			}
		case !other && made[n] != nil:
			if fi, err := side.Lstat(d.Lock); err == nil && os.SameFile(fi, made[n]) {
				_ = side.Remove(d.Lock)
			}
			made[n] = nil
		}
	}
	i.locks[key] = made
	return nil
}

func (i *signIns) unlock() {
	i.mu.Lock()
	defer i.mu.Unlock()
	for rel, made := range i.locks {
		for n, base := range [2]string{realSide: i.home, sharedSide: i.store} {
			path := filepath.Join(base, rel)
			if fi, err := os.Lstat(path); err == nil && made[n] != nil && os.SameFile(fi, made[n]) {
				_ = syscall.Rmdir(path)
			}
		}
	}
}

func (i *signIns) link(root *os.Root, d AgentDir, f string) error {
	i.mu.Lock()
	err := i.adopt(root, d, f)
	i.mu.Unlock()
	return errors.Join(err, pointTo(root, filepath.Join(OwnAgents, d.Dir, f), filepath.Join(i.store, d.Dir, f)))
}

func (i *signIns) unlink(root *os.Root, d AgentDir) error {
	dir, shared := filepath.Join(OwnAgents, d.Dir), filepath.Join(i.store, d.Dir)
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		at := filepath.Join(dir, e.Name())
		to, err := root.Readlink(at)
		if err != nil || !inside(to, shared) || slices.ContainsFunc(d.SignIn, func(f string) bool { return filepath.Clean(f) == e.Name() }) {
			continue
		}
		if err := root.Remove(at); err != nil {
			return err
		}
	}
	return nil
}

func (i *signIns) adopt(root *os.Root, d AgentDir, f string) error {
	own, rel := filepath.Join(OwnAgents, d.Dir, f), filepath.Join(d.Dir, f)
	fi, err := root.Lstat(own)
	if err != nil || !fi.Mode().IsRegular() || !exists(filepath.Join(i.home, rel)) {
		return nil
	}
	store, err := os.OpenRoot(i.store)
	if err != nil {
		return err
	}
	defer store.Close()
	if cur, err := store.Lstat(rel); err != nil || fi.ModTime().After(cur.ModTime()) {
		b, fi, err := ReadPlain(root, own)
		if err == nil {
			err = ReplaceFile(store, rel, b, fi)
		}
		if err != nil && !errors.Is(err, errNotPlain) {
			return err
		}
	}
	if err := root.Remove(own); err != nil {
		return err
	}
	return pointTo(root, own, filepath.Join(i.store, rel))
}

func (i *signIns) knows(botDir string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.bots[botDir] = true
}

func (i *signIns) adoptAll() {
	i.mu.Lock()
	defer i.mu.Unlock()
	for dir := range i.bots {
		root, err := os.OpenRoot(dir)
		if errors.Is(err, fs.ErrNotExist) {
			delete(i.bots, dir)
			continue
		}
		i.report("open the folder of a bot", dir, err)
		if err != nil {
			continue
		}
		for _, d := range i.dirs {
			for _, f := range d.SignIn {
				if !strings.HasSuffix(f, "/") {
					i.report("take over a sign-in that a bot renewed", filepath.Join(dir, OwnAgents, d.Dir, f), i.adopt(root, d, f))
				}
			}
		}
		root.Close()
	}
}
