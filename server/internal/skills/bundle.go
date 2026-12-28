package skills

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"acorn/internal/domain"
)

const (
	MaxFiles     = 300
	MaxFileSize  = 5 << 20
	MaxTotalSize = 12 << 20
	maxPathLen   = 240
	maxShown     = 512 << 10
)

type File struct {
	Path    string `json:"path"`
	Size    int    `json:"size"`
	Program bool   `json:"program"`
	Text    bool   `json:"text"`
	Change  string `json:"change,omitempty"`

	Executable bool   `json:"-"`
	Data       []byte `json:"-"`
}

const (
	FileAdded   = "added"
	FileChanged = "changed"
	FileRemoved = "removed"
)

func newFile(name string, data []byte, executable bool) File {
	return File{Path: name, Size: len(data), Data: data, Executable: executable,
		Program: executable || isProgram(name, data), Text: len(data) <= maxShown && isText(data)}
}

var programEndings = []string{".sh", ".bash", ".zsh", ".fish", ".command", ".py", ".pyw", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl", ".php", ".lua",
	".ps1", ".bat", ".cmd", ".exe", ".dll", ".so", ".dylib", ".jar", ".app", ".scpt", ".applescript", ".wasm", ".go", ".r"}

func isProgram(name string, data []byte) bool {
	if slices.Contains(programEndings, strings.ToLower(path.Ext(name))) {
		return true
	}
	for _, magic := range []string{"#!", "\x7fELF", "MZ", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe", "\xfe\xed\xfa\xcf"} {
		if bytes.HasPrefix(data, []byte(magic)) {
			return true
		}
	}
	return false
}

func isText(b []byte) bool { return utf8.Valid(b) && !bytes.ContainsRune(b, 0) }

func (f File) IsText() bool { return isText(f.Data) }

type Bundle struct {
	Meta
	Files   []File
	Skipped []File
}

func inOrder(files []File) []File {
	return slices.SortedFunc(slices.Values(files), func(a, b File) int { return strings.Compare(a.Path, b.Path) })
}

func NewBundle(files []File) (Bundle, error) {
	files = inOrder(files)
	if len(files) > MaxFiles {
		return Bundle{}, invalid("the folder has more than %d files", MaxFiles)
	}
	total := 0
	seen := map[string]bool{}
	b := Bundle{Files: files}
	for _, f := range files {
		if p, ok := CleanPath(f.Path); !ok || p != f.Path {
			return Bundle{}, invalid("the file name %q is not allowed", f.Path)
		}
		low := strings.ToLower(f.Path)
		if seen[low] {
			return Bundle{}, invalid("the folder has two files named %s", f.Path)
		}
		seen[low] = true
		if total += len(f.Data); len(f.Data) > MaxFileSize || total > MaxTotalSize {
			return Bundle{}, invalid("the folder is too large (at most %d MB, one file at most %d MB)", MaxTotalSize>>20, MaxFileSize>>20)
		}
	}
	md := b.File(FileName)
	if md == nil {
		return Bundle{}, invalid("the folder has no SKILL.md")
	}
	m, err := Parse(string(md.Data))
	if err != nil {
		return Bundle{}, err
	}
	b.Meta = m
	return b, nil
}

func (b Bundle) File(name string) *File {
	for i := range b.Files {
		if b.Files[i].Path == name {
			return &b.Files[i]
		}
	}
	return nil
}

func (b Bundle) Hash() string {
	h := sha256.New()
	for _, f := range b.Files {
		sum := sha256.Sum256(f.Data)
		fmt.Fprintf(h, "%s\x00%t\x00%x\n", f.Path, f.Executable, sum)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func CleanPath(p string) (string, bool) {
	if p == "" || len(p) > maxPathLen || strings.ContainsAny(p, "\\:") || strings.HasPrefix(p, "/") || !utf8.ValidString(p) {
		return "", false
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	return c, true
}

const gitFolder = ".git"

func litter(p string) bool {
	return slices.ContainsFunc(strings.Split(p, "/"), func(part string) bool {
		return part == "__MACOSX" || part == ".DS_Store" || strings.HasPrefix(part, "._")
	})
}

func junk(p string) bool { return litter(p) || slices.Contains(strings.Split(p, "/"), gitFolder) }

type Origin struct {
	URL    string `json:"url"`
	Commit string `json:"commit,omitempty"`
	Hash   string `json:"hash"`
}

func (l *Library) Bundle(_ context.Context, name string) (Bundle, error) {
	files, skipped, err := l.readFolder(name)
	if err != nil {
		return Bundle{}, err
	}
	b, err := NewBundle(files)
	b.Skipped = skipped
	return b, err
}

func (l *Library) readFolder(name string) (files, skipped []File, err error) {
	if !ValidName(name) {
		return nil, nil, ErrNotFound
	}
	root := filepath.Join(l.dir, name)
	total := 0
	skip := func(rel string, size int64) {
		if len(skipped) >= MaxFiles {
			top, _, below := strings.Cut(rel, "/")
			if below {
				rel, size = top+"/", 0
			}
			if slices.ContainsFunc(skipped[MaxFiles:], func(f File) bool { return f.Path == rel }) {
				return
			}
		}
		skipped = append(skipped, File{Path: rel, Size: int(size)})
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case rel == ".":
			return nil
		case litter(rel):
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case d.IsDir() && d.Name() == gitFolder:
			skip(rel+"/", 0)
			return filepath.SkipDir
		case d.IsDir():
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if _, ok := CleanPath(rel); !ok || junk(rel) || !fi.Mode().IsRegular() || fi.Size() > MaxFileSize || total+int(fi.Size()) > MaxTotalSize || len(files) >= MaxFiles {
			skip(rel, fi.Size())
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		total += len(b)
		files = append(files, newFile(rel, b, fi.Mode()&0o111 != 0))
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = ErrNotFound
	}
	return files, skipped, err
}

func (l *Library) installed(name string) (*Bundle, error) {
	files, skipped, err := l.readFolder(name)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Bundle{Files: inOrder(files), Skipped: skipped}, nil
}

func (l *Library) taken(name string) (bool, error) {
	_, err := os.Lstat(filepath.Join(l.dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (l *Library) installLocked(b Bundle, origin *Origin) (Skill, error) {
	folder := filepath.Join(l.dir, b.Name)
	exists, err := l.taken(b.Name)
	if err != nil {
		return Skill{}, err
	}
	idx, err := l.readIndex()
	if err != nil {
		return Skill{}, err
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return Skill{}, err
	}
	tmp, err := os.MkdirTemp(l.dir, ".new-*")
	if err != nil {
		return Skill{}, err
	}
	defer os.RemoveAll(tmp)
	for _, f := range b.Files {
		to := filepath.Join(tmp, filepath.FromSlash(f.Path))
		mode := fs.FileMode(0o644)
		if f.Executable {
			mode = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return Skill{}, invalid("the file name %q is not allowed", f.Path)
		}
		if err := os.WriteFile(to, f.Data, mode); err != nil {
			return Skill{}, err
		}
		if err := os.Chmod(to, mode); err != nil {
			return Skill{}, err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return Skill{}, err
	}
	old := tmp + "-old"
	if exists {
		if err := os.Rename(folder, old); err != nil {
			return Skill{}, err
		}
	}
	if err := os.Rename(tmp, folder); err != nil {
		if exists {
			err = errors.Join(err, os.Rename(old, folder))
		}
		return Skill{}, err
	}
	if err := os.RemoveAll(old); err != nil {
		slog.Warn("skills: remove the old folder", "skill", b.Name, "err", err)
	}
	e, now := idx[b.Name], domain.Now()
	if !exists || e.CreatedAt.IsZero() {
		e = indexEntry{Source: SourceUser, CreatedAt: now}
	}
	e.UpdatedAt, e.Origin = now, nil
	if origin != nil {
		o := *origin
		o.Hash = b.Hash()
		e.Origin = &o
	}
	idx[b.Name] = e
	if err := l.writeIndex(idx); err != nil {
		return Skill{}, err
	}
	s, _, err := l.load(b.Name, idx)
	if err != nil {
		return Skill{}, err
	}
	action := "created"
	if exists {
		action = "updated"
	}
	l.publish(b.Name, action)
	return s, nil
}
