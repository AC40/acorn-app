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

type Manager struct {
	dataDir string
}

func New(dataDir string) *Manager { return &Manager{dataDir: dataDir} }

var ErrOutside = errors.New("path leaves its folder")

func (m *Manager) SharedDir() string { return filepath.Join(m.dataDir, "shared") }

func (m *Manager) BotDir(handle string) string { return filepath.Join(m.dataDir, "bots", handle) }

func (m *Manager) HomeDir(handle string) string { return filepath.Join(m.BotDir(handle), "home") }

func (m *Manager) BinDir(handle string) string { return filepath.Join(m.BotDir(handle), "bin") }

func (m *Manager) UploadsDir() string { return filepath.Join(m.dataDir, "uploads") }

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
			return home, nil
		}
		if to, err := os.Readlink(link); err == nil && to == m.SharedDir() {
			return home, nil
		}
		if err := os.Remove(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	if err := os.Symlink(m.SharedDir(), link); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	return home, nil
}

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

var textTypes = map[string]string{
	".md": "text/markdown", ".markdown": "text/markdown", ".txt": "text/plain", ".text": "text/plain", ".log": "text/x-log",
	".csv": "text/csv", ".tsv": "text/tab-separated-values", ".rst": "text/x-rst", ".org": "text/org", ".tex": "text/x-tex",
	".ics": "text/calendar", ".vcf": "text/vcard", ".vtt": "text/vtt", ".diff": "text/x-patch", ".patch": "text/x-patch",
	".c": "text/x-csrc", ".h": "text/x-chdr", ".cpp": "text/x-c++src", ".go": "text/x-go", ".java": "text/x-java",
	".kt": "text/x-kotlin", ".lua": "text/x-lua", ".py": "text/x-python", ".rs": "text/rust",
	".yaml": "application/yaml", ".yml": "application/yaml", ".toml": "application/toml", ".sql": "application/sql",
	".sh": "application/x-shellscript", ".srt": "application/x-subrip",
}

func MimeType(name string, head []byte) string {
	if t := textTypes[strings.ToLower(filepath.Ext(name))]; strings.HasPrefix(t, "text/") {
		return t + "; charset=utf-8"
	} else if t != "" {
		return t
	}
	if t := mime.TypeByExtension(filepath.Ext(name)); t != "" {
		return t
	}
	if head != nil {
		return http.DetectContentType(head)
	}
	return "application/octet-stream"
}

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
	for _, dir := range []string{home, shared} {
		if real, err := filepath.EvalSymlinks(dir); err == nil && !within(full, dir) && within(full, real) {
			r, _ := filepath.Rel(real, full)
			full = filepath.Join(dir, r)
			break
		}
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
