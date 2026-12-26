package files

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"acorn/internal/domain"
)

// Root is a folder the API can browse.
type Root struct {
	Dir string
	// shared is the folder that links inside Dir may lead into ("" = none).
	shared string
}

// BotRoot is the root of a bot's home; its shared link may be followed.
func (m *Manager) BotRoot(handle string) Root {
	return Root{Dir: m.HomeDir(handle), shared: m.SharedDir()}
}

// SharedRoot is the shared folder.
func (m *Manager) SharedRoot() Root { return Root{Dir: m.SharedDir()} }

// folders are the open folders of a Root, its own one first. Everything is
// read and written through them: the bot owns these files and can put a link
// in the place of a file at any moment, also between a check and the use. An
// os.Root never follows a link that leads out.
type folders []*os.Root

// place is a file or folder, after the links on the way to it were followed.
type place struct {
	in  *os.Root
	rel string // "." is the folder itself
}

func (r Root) open() (folders, error) {
	var in folders
	for _, dir := range []string{r.Dir, r.shared} {
		if dir == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			var f *os.Root
			if f, err = os.OpenRoot(real); err == nil {
				in = append(in, f)
			}
		}
		if err != nil {
			in.Close()
			return nil, err
		}
	}
	return in, nil
}

func (in folders) Close() {
	for _, f := range in {
		_ = f.Close()
	}
}

// find follows the links of a slash path below the first folder. What does
// not exist yet has the place where it would be made. A path that leaves the
// folders gives ErrOutside.
func (in folders) find(p string) (place, error) {
	probe, rest := filepath.Join(in[0].Name(), filepath.FromSlash(path.Clean("/"+p))), ""
	for {
		real, err := filepath.EvalSymlinks(probe)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			probe, rest = filepath.Dir(probe), filepath.Join(filepath.Base(probe), rest)
			continue
		case err != nil:
			return place{}, err
		}
		for _, f := range in {
			if within(real, f.Name()) {
				rel, _ := filepath.Rel(f.Name(), real)
				return place{f, filepath.Join(rel, rest)}, nil
			}
		}
		return place{}, ErrOutside
	}
}

// child is where an entry of a folder is; p is its slash path.
func (in folders) child(dir place, e os.DirEntry, p string) (place, error) {
	if e.Type()&fs.ModeSymlink != 0 {
		return in.find(p)
	}
	return place{dir.in, filepath.Join(dir.rel, e.Name())}, nil
}

func (p place) path() string { return filepath.Join(p.in.Name(), p.rel) }

func (p place) stat() (os.FileInfo, error) { return p.in.Stat(p.rel) }

// open opens a file or folder for reading. It does not wait for the other end
// of a pipe that a bot has put there.
func (p place) open() (*os.File, os.FileInfo, error) {
	f, err := p.in.OpenFile(p.rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

func (p place) readDir() ([]os.DirEntry, error) {
	f, _, err := p.open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	des, err := f.ReadDir(-1)
	slices.SortFunc(des, func(a, b os.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return des, err
}

// save writes a file whole or not at all. One that is there keeps its mode.
func (p place) save(src io.Reader) error {
	mode, old := os.FileMode(0o644), false
	if fi, err := p.stat(); err == nil {
		mode, old = fi.Mode().Perm(), true
	}
	tmp := filepath.Join(filepath.Dir(p.rel), ".acorn-"+domain.NewID())
	f, err := p.in.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() { _ = p.in.Remove(tmp) }() // gone after the rename
	_, err = io.Copy(f, src)
	if err == nil && old {
		err = f.Chmod(mode) // whatever the umask took away
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return p.in.Rename(tmp, p.rel)
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && filepath.IsLocal(rel)
}

// Resolve maps a slash path inside root to a real path, refusing anything
// that leaves the root (by ".." or by links that point elsewhere). The path
// is for showing: what is there can be another file a moment later.
func (r Root) Resolve(p string) (string, error) {
	in, err := r.open()
	if err != nil {
		return "", err
	}
	defer in.Close()
	at, err := in.find(p)
	if err != nil {
		return "", err
	}
	return at.path(), nil
}

// List lists a folder.
func (r Root) List(p string) ([]domain.FileEntry, error) {
	in, err := r.open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	dir, err := in.find(p)
	if err != nil {
		return nil, err
	}
	des, err := dir.readDir()
	if err != nil {
		return nil, err
	}
	base := path.Clean("/" + p)
	out := make([]domain.FileEntry, 0, len(des))
	for _, de := range des {
		child := path.Join(base, de.Name())
		var fi os.FileInfo
		at, err := in.child(dir, de, child)
		if err == nil {
			fi, err = at.stat()
		} else if errors.Is(err, ErrOutside) {
			fi, err = de.Info() // the link itself, so that it can be deleted
		}
		if err != nil {
			continue
		}
		out = append(out, entry(child, fi))
	}
	slices.SortStableFunc(out, func(a, b domain.FileEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// entry describes what is at a slash path. A link has its own name and all
// else of its target.
func entry(p string, fi os.FileInfo) domain.FileEntry {
	e := domain.FileEntry{Name: path.Base(p), Path: p, IsDir: fi.IsDir(), ModifiedAt: fi.ModTime().UTC()}
	if fi.IsDir() {
		e.MimeType = "inode/directory"
	} else {
		e.Size = fi.Size()
		e.MimeType = MimeType(fi.Name(), nil)
	}
	return e
}

// Open opens a file for reading.
func (r Root) Open(p string) (*os.File, os.FileInfo, error) {
	in, err := r.open()
	if err != nil {
		return nil, nil, err
	}
	defer in.Close()
	at, err := in.find(p)
	if err != nil {
		return nil, nil, err
	}
	f, fi, err := at.open()
	if err != nil {
		return nil, nil, err
	}
	if fi.IsDir() {
		f.Close()
		return nil, nil, fmt.Errorf("%s is a folder", p)
	}
	return f, fi, nil
}

// Write writes a file atomically, creating folders as needed.
func (r Root) Write(p string, src io.Reader) (domain.FileEntry, error) {
	in, err := r.open()
	if err != nil {
		return domain.FileEntry{}, err
	}
	defer in.Close()
	at, err := in.find(p)
	if err != nil {
		return domain.FileEntry{}, err
	}
	if at.rel == "." {
		return domain.FileEntry{}, ErrOutside
	}
	if err := at.in.MkdirAll(filepath.Dir(at.rel), 0o755); err != nil {
		return domain.FileEntry{}, err
	}
	if err := at.save(src); err != nil {
		return domain.FileEntry{}, err
	}
	fi, err := at.stat()
	if err != nil {
		return domain.FileEntry{}, err
	}
	return entry(path.Clean("/"+p), fi), nil
}

// Delete removes a file or folder (recursively), or a link but not its
// target. The root itself and the shared link cannot be removed.
func (r Root) Delete(p string) error {
	clean := path.Clean("/" + p)
	if clean == "/" {
		return ErrOutside
	}
	in, err := r.open()
	if err != nil {
		return err
	}
	defer in.Close()
	if at, err := in.find(clean); clean == "/shared" && err == nil && at.rel == "." {
		return ErrOutside
	}
	dir, err := in.find(path.Dir(clean))
	if err != nil {
		return err
	}
	return RemoveTreeIn(dir.in, filepath.Join(dir.rel, path.Base(clean)))
}
