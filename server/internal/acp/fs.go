package acp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FSPolicy limits agent file access to a set of root folders (the bot's work
// dir and its shared folder). Symlinks are resolved before the check.
type FSPolicy struct {
	Roots []string
	// ReadRoots may be read but not written (the skill library).
	ReadRoots []string
}

// WithReadOnly returns the policy with more folders the agent may read but
// not write.
func (f FSPolicy) WithReadOnly(dirs ...string) FSPolicy {
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if r, err := filepath.EvalSymlinks(d); err == nil {
			d = r
		}
		f.ReadRoots = append(f.ReadRoots, filepath.Clean(d))
	}
	return f
}

// NewFSPolicy builds a policy for workDir plus extra roots. The shared folder
// workDir/shared (usually a symlink) is added automatically when present.
func NewFSPolicy(workDir string, extra ...string) FSPolicy {
	var roots []string
	add := func(p string) {
		if p == "" {
			return
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		p = filepath.Clean(p)
		for _, x := range roots {
			if x == p {
				return
			}
		}
		roots = append(roots, p)
	}
	add(workDir)
	if workDir != "" {
		if _, err := os.Stat(filepath.Join(workDir, "shared")); err == nil {
			add(filepath.Join(workDir, "shared"))
		}
	}
	for _, e := range extra {
		add(e)
	}
	return FSPolicy{Roots: roots}
}

// resolve returns the real path of p (following symlinks of the longest
// existing prefix) and checks that it is inside a root.
func (f FSPolicy) resolve(p string) (string, error) { return f.resolveFor(p, false) }

func (f FSPolicy) resolveFor(p string, write bool) (string, error) {
	if !filepath.IsAbs(p) {
		return "", &RPCError{Code: CodeInvalidParams, Message: "path must be absolute: " + p}
	}
	p = filepath.Clean(p)
	real := p
	// Walk up until a part exists, resolve it, re-append the rest.
	rest := ""
	cur := p
	for {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			real = filepath.Join(r, rest)
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
	for _, root := range f.Roots {
		if real == root || strings.HasPrefix(real, root+string(filepath.Separator)) {
			return real, nil
		}
	}
	for _, root := range f.ReadRoots {
		if real == root || strings.HasPrefix(real, root+string(filepath.Separator)) {
			if write {
				return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("access denied: %s is read-only", p)}
			}
			return real, nil
		}
	}
	return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("access denied: %s is outside the bot's folders (%s)", p, strings.Join(f.Roots, ", "))}
}

// maxReadBytes caps fs/read_text_file.
const maxReadBytes = 10 << 20

// ReadTextFile implements fs/read_text_file. line is 1-based.
func (f FSPolicy) ReadTextFile(path string, line, limit *int) (string, error) {
	real, err := f.resolve(path)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(real)
	if err != nil {
		if os.IsNotExist(err) {
			return "", &RPCError{Code: CodeNotFound, Message: "file not found: " + path}
		}
		return "", err
	}
	if st.IsDir() {
		return "", &RPCError{Code: CodeInvalidParams, Message: path + " is a directory"}
	}
	if st.Size() > maxReadBytes && line == nil && limit == nil {
		return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("file is too large (%d bytes); read it with line and limit", st.Size())}
	}
	b, err := os.ReadFile(real)
	if err != nil {
		return "", err
	}
	s := string(b)
	if line == nil && limit == nil {
		return s, nil
	}
	lines := strings.SplitAfter(s, "\n")
	start := 0
	if line != nil && *line > 1 {
		start = *line - 1
	}
	if start > len(lines) {
		start = len(lines)
	}
	end := len(lines)
	if limit != nil && start+*limit < end {
		end = start + *limit
	}
	return strings.Join(lines[start:end], ""), nil
}

// WriteTextFile implements fs/write_text_file (creates parent folders).
func (f FSPolicy) WriteTextFile(path, content string) error {
	real, err := f.resolveFor(path, true)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(real); err == nil {
		mode = st.Mode().Perm()
	}
	return os.WriteFile(real, []byte(content), mode)
}
