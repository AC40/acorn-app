// Package files manages bot homes (data/bots/<handle>/home, with a "shared"
// link to data/shared) and gives the API safe list/read/write/delete inside
// them.
package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"acorn/internal/domain"
)

// Manager knows the data folder layout.
type Manager struct {
	dataDir string
}

// New returns a manager for dataDir (absolute).
func New(dataDir string) *Manager { return &Manager{dataDir: dataDir} }

// ErrOutside is returned for paths that leave their root.
var ErrOutside = errors.New("path leaves its folder")

// SharedDir is the folder all bots share.
func (m *Manager) SharedDir() string { return filepath.Join(m.dataDir, "shared") }

// BotDir is data/bots/<handle>.
func (m *Manager) BotDir(handle string) string { return filepath.Join(m.dataDir, "bots", handle) }

// HomeDir is the bot's home and working folder.
func (m *Manager) HomeDir(handle string) string { return filepath.Join(m.BotDir(handle), "home") }

// BinDir is put first on the bot's PATH.
func (m *Manager) BinDir(handle string) string { return filepath.Join(m.BotDir(handle), "bin") }

// UploadsDir holds uploaded files.
func (m *Manager) UploadsDir() string { return filepath.Join(m.dataDir, "uploads") }

// EnsureHome creates the bot's folders and the shared link. It is safe to
// call again.
func (m *Manager) EnsureHome(handle string) (string, error) {
	if !ValidHandle(handle) {
		return "", fmt.Errorf("invalid handle %q", handle)
	}
	home := m.HomeDir(handle)
	for _, d := range []string{home, m.BinDir(handle), m.SharedDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	link := filepath.Join(home, "shared")
	if fi, err := os.Lstat(link); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return home, nil
		}
		return home, nil // a real folder named shared: leave it alone
	}
	// Two sessions of a new bot can start at the same time: the link of the
	// other one is as good.
	if err := os.Symlink(m.SharedDir(), link); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	return home, nil
}

// ValidHandle reports whether h is a safe handle: lowercase letters,
// digits, "-" and "_", 1-32 characters, starting with a letter or digit.
func ValidHandle(h string) bool {
	if len(h) == 0 || len(h) > 32 {
		return false
	}
	for i, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// Root is a folder the API can browse.
type Root struct {
	Dir string
	// Allowed are the folders symlinks inside Dir may point into.
	Allowed []string
}

// BotRoot is the root of a bot's home; its shared link may be followed.
func (m *Manager) BotRoot(handle string) Root {
	return Root{Dir: m.HomeDir(handle), Allowed: []string{m.SharedDir()}}
}

// SharedRoot is the shared folder.
func (m *Manager) SharedRoot() Root { return Root{Dir: m.SharedDir()} }

// Resolve maps a slash path inside root to a real path, refusing anything
// that leaves the root (by "..", absolute tricks, or symlinks that point
// elsewhere).
func (r Root) Resolve(p string) (string, error) {
	clean := path.Clean("/" + strings.ReplaceAll(p, "\\", "/"))
	full := filepath.Join(r.Dir, filepath.FromSlash(clean))
	if !within(full, r.Dir) {
		return "", ErrOutside
	}
	// Check the deepest existing ancestor after resolving symlinks.
	probe := full
	for {
		real, err := filepath.EvalSymlinks(probe)
		if err == nil {
			rest, _ := filepath.Rel(probe, full)
			if !r.allowed(real) {
				return "", ErrOutside
			}
			if rest == "." {
				return real, nil
			}
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", ErrOutside
		}
		probe = parent
	}
}

func (r Root) allowed(real string) bool {
	rootReal, err := filepath.EvalSymlinks(r.Dir)
	if err != nil {
		rootReal = r.Dir
	}
	if within(real, rootReal) {
		return true
	}
	for _, a := range r.Allowed {
		ar, err := filepath.EvalSymlinks(a)
		if err != nil {
			ar = a
		}
		if within(real, ar) {
			return true
		}
	}
	return false
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// List lists a folder.
func (r Root) List(p string) ([]domain.FileEntry, error) {
	full, err := r.Resolve(p)
	if err != nil {
		return nil, err
	}
	des, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	base := path.Clean("/" + p)
	out := make([]domain.FileEntry, 0, len(des))
	for _, de := range des {
		fi, err := os.Stat(filepath.Join(full, de.Name())) // follow links
		if err != nil {
			continue
		}
		out = append(out, entry(path.Join(base, de.Name()), fi))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func entry(p string, fi os.FileInfo) domain.FileEntry {
	e := domain.FileEntry{Name: fi.Name(), Path: p, IsDir: fi.IsDir(), ModifiedAt: fi.ModTime().UTC()}
	if fi.IsDir() {
		e.MimeType = "inode/directory"
	} else {
		e.Size = fi.Size()
		e.MimeType = MimeType(fi.Name(), nil)
	}
	return e
}

// MimeType guesses a type from the name, then from content.
func MimeType(name string, head []byte) string {
	if t := mime.TypeByExtension(filepath.Ext(name)); t != "" {
		return t
	}
	if head != nil {
		return http.DetectContentType(head)
	}
	return "application/octet-stream"
}

// Open opens a file for reading.
func (r Root) Open(p string) (*os.File, os.FileInfo, error) {
	full, err := r.Resolve(p)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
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
	full, err := r.Resolve(p)
	if err != nil {
		return domain.FileEntry{}, err
	}
	if full == r.Dir {
		return domain.FileEntry{}, ErrOutside
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return domain.FileEntry{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".upload-*")
	if err != nil {
		return domain.FileEntry{}, err
	}
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return domain.FileEntry{}, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return domain.FileEntry{}, err
	}
	if err := os.Rename(tmp.Name(), full); err != nil {
		os.Remove(tmp.Name())
		return domain.FileEntry{}, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return domain.FileEntry{}, err
	}
	return entry(path.Clean("/"+p), fi), nil
}

// Delete removes a file or folder (recursively). The root itself and the
// shared link cannot be removed.
func (r Root) Delete(p string) error {
	clean := path.Clean("/" + p)
	if clean == "/" {
		return ErrOutside
	}
	lexical := filepath.Join(r.Dir, filepath.FromSlash(clean))
	if fi, err := os.Lstat(lexical); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if clean == "/shared" && len(r.Allowed) > 0 {
			return ErrOutside
		}
		if !within(lexical, r.Dir) {
			return ErrOutside
		}
		return os.Remove(lexical) // remove the link, not its target
	}
	full, err := r.Resolve(p)
	if err != nil {
		return err
	}
	if !r.allowed(full) || full == r.Dir {
		return ErrOutside
	}
	for _, a := range r.Allowed {
		if ar, err := filepath.EvalSymlinks(a); err == nil && ar == full {
			return ErrOutside
		}
	}
	return os.RemoveAll(full)
}

// Rename moves a bot's folder when its handle changes and fixes nothing
// else: the shared link is absolute and still valid.
func (m *Manager) Rename(oldHandle, newHandle string) error {
	if !ValidHandle(newHandle) {
		return fmt.Errorf("invalid handle %q", newHandle)
	}
	src, dst := m.BotDir(oldHandle), m.BotDir(newHandle)
	if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
		_, err := m.EnsureHome(newHandle)
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("a folder for %q already exists", newHandle)
	}
	return os.Rename(src, dst)
}

// BotPath maps a path a bot names (absolute, "~/…", or relative to its
// home) to the folder it is in: its home (root "bot:<botID>") or the shared
// folder (root "shared", also when reached through the home's "shared"
// link). It returns the root's name, the slash path inside it and the
// root. Paths elsewhere, or that leave a root through ".." or a symlink,
// give ErrOutside.
func (m *Manager) BotPath(handle, botID, p string) (string, string, Root, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", "", Root{}, errors.New("no path given")
	}
	home, shared := m.HomeDir(handle), m.SharedDir()
	var full string
	switch {
	case p == "~":
		full = home
	case strings.HasPrefix(p, "~/"):
		full = filepath.Join(home, p[2:])
	case filepath.IsAbs(p):
		full = filepath.Clean(p)
	default:
		full = filepath.Join(home, p)
	}
	linked := filepath.Join(home, "shared")
	var name, rel string
	var root Root
	switch {
	case within(full, linked):
		r, _ := filepath.Rel(linked, full)
		name, rel, root = "shared", r, m.SharedRoot()
	case within(full, shared):
		r, _ := filepath.Rel(shared, full)
		name, rel, root = "shared", r, m.SharedRoot()
	case within(full, home):
		r, _ := filepath.Rel(home, full)
		name, rel, root = "bot:"+botID, r, m.BotRoot(handle)
	default:
		return "", "", Root{}, ErrOutside
	}
	rel = path.Clean("/" + filepath.ToSlash(rel))
	if _, err := root.Resolve(rel); err != nil {
		return "", "", Root{}, err
	}
	return name, rel, root, nil
}

// SaveUpload copies src into the uploads folder as a new upload (the
// caller stores the record). At most max bytes are taken; a longer src
// gives an error and leaves nothing behind.
func (m *Manager) SaveUpload(name string, src io.Reader, max int64) (domain.Upload, error) {
	id := domain.NewID()
	name = filepath.Base(name)
	if name == "." || name == "/" || name == "" {
		name = "file"
	}
	dir := filepath.Join(m.UploadsDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return domain.Upload{}, err
	}
	full := filepath.Join(dir, name)
	out, err := os.Create(full)
	if err != nil {
		return domain.Upload{}, err
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(src, head)
	head = head[:n]
	size, err := io.Copy(out, io.LimitReader(io.MultiReader(strings.NewReader(string(head)), src), max+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && size > max {
		err = fmt.Errorf("the file is larger than %d MB", max>>20)
	}
	if err != nil {
		os.RemoveAll(dir)
		return domain.Upload{}, err
	}
	mt := MimeType(name, head)
	if parsed, _, err := mime.ParseMediaType(mt); err == nil {
		mt = parsed
	}
	return domain.Upload{AttachmentRef: domain.AttachmentRef{ID: id, Name: name, MimeType: mt, Size: size,
		URL: "/api/uploads/" + id}, Path: full, CreatedAt: domain.Now()}, nil
}
