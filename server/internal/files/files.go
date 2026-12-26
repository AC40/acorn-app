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
		if fi.Mode()&os.ModeSymlink == 0 {
			return home, nil // a real folder named shared: leave it alone
		}
		if to, err := os.Readlink(link); err == nil && to == m.SharedDir() {
			return home, nil
		}
		// The data folder moved, or the bot changed the link.
		if err := os.Remove(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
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
		os.RemoveAll(dir)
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
