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

// Limits of one skill folder that comes from outside.
const (
	MaxFiles     = 300
	MaxFileSize  = 5 << 20
	MaxTotalSize = 12 << 20
	maxPathLen   = 240
	// maxShown is the longest text a client gets to read.
	maxShown = 512 << 10
)

// File is one file of a skill folder.
type File struct {
	Path string `json:"path"` // relative to the folder, with slashes
	Size int    `json:"size"`
	// Program: it can be run (its executable bit, its ending or its first bytes say so).
	Program bool `json:"program"`
	// Text: a client can show it.
	Text bool `json:"text"`
	// Change is "added", "changed" or "removed" against the installed skill
	// ("" = the same, or there is none).
	Change string `json:"change,omitempty"`

	Executable bool   `json:"-"`
	Data       []byte `json:"-"`
}

// Changes of a file.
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

// IsText says whether the content is text, however long it is.
func (f File) IsText() bool { return isText(f.Data) }

// Bundle is a whole skill folder in memory: SKILL.md and what lies next to it.
type Bundle struct {
	Meta
	Files []File
	// Skipped is what an installed folder holds beside that: links, .git, and
	// files over the limits. They have no data. A path that ends with a slash
	// is a whole folder.
	Skipped []File
}

func inOrder(files []File) []File {
	return slices.SortedFunc(slices.Values(files), func(a, b File) int { return strings.Compare(a.Path, b.Path) })
}

// NewBundle checks the files of a folder. The paths must be clean (CleanPath).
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
		// On a Mac "A.md" and "a.md" are one file: what was shown must be what is installed.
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

// File returns the file at a path, or nil.
func (b Bundle) File(name string) *File {
	for i := range b.Files {
		if b.Files[i].Path == name {
			return &b.Files[i]
		}
	}
	return nil
}

// Hash changes when any file, its place or its executable bit changes.
func (b Bundle) Hash() string {
	h := sha256.New()
	for _, f := range b.Files {
		sum := sha256.Sum256(f.Data)
		fmt.Fprintf(h, "%s\x00%t\x00%x\n", f.Path, f.Executable, sum)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// CleanPath takes a path from an archive. ok is false when it could lead out
// of the folder or shows as something else than it is.
func CleanPath(p string) (string, bool) {
	if p == "" || len(p) > maxPathLen || strings.ContainsAny(p, "\\:") || strings.HasPrefix(p, "/") || !utf8.ValidString(p) {
		return "", false
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // also marks that turn the direction of writing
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

// litter is what a Mac leaves in folders. Nobody misses it.
func litter(p string) bool {
	return slices.ContainsFunc(strings.Split(p, "/"), func(part string) bool {
		return part == "__MACOSX" || part == ".DS_Store" || strings.HasPrefix(part, "._")
	})
}

// junk is what nobody wants to install.
func junk(p string) bool { return litter(p) || slices.Contains(strings.Split(p, "/"), gitFolder) }

// Origin is where an imported skill came from.
type Origin struct {
	// URL is the address it can be fetched from again.
	URL string `json:"url"`
	// Commit is the Git commit it was taken from, when known.
	Commit string `json:"commit,omitempty"`
	// Hash is the content as it was installed.
	Hash string `json:"hash"`
}

// Bundle reads an installed skill with all its files.
func (l *Library) Bundle(_ context.Context, name string) (Bundle, error) {
	files, skipped, err := l.readFolder(name)
	if err != nil {
		return Bundle{}, err
	}
	b, err := NewBundle(files)
	b.Skipped = skipped
	return b, err
}

// readFolder reads the folder of a skill, whether its SKILL.md is valid or
// not. Links and files over the limits are only there when somebody put them
// by hand; they are named but not read.
func (l *Library) readFolder(name string) (files, skipped []File, err error) {
	if !ValidName(name) {
		return nil, nil, ErrNotFound
	}
	root := filepath.Join(l.dir, name)
	total := 0
	skip := func(rel string, size int64) {
		if len(skipped) >= MaxFiles { // so many that only the folder in the skill is named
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

// installed returns what is in the folder of a name; nil when there is none.
// A folder counts also when its SKILL.md is not valid: it is in the way of
// another skill, and an import can repair it.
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

// taken says whether a name has a folder already.
func (l *Library) taken(name string) (bool, error) {
	_, err := os.Lstat(filepath.Join(l.dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// install writes a whole folder in the place of the one that is there, with
// all its files. Callers hold mu.
func (l *Library) install(b Bundle, origin *Origin) (Skill, error) {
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
	// Names with a dot are no skills, so nobody sees a half written folder.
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
		if err := os.Chmod(to, mode); err != nil { // whatever the umask is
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
	// Only when the new one is in its place. A folder without the right to write
	// can stay behind; the skill is installed all the same.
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
