package acp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type FSPolicy struct {
	Roots     []string
	ReadRoots []string
}

func NewFSPolicy(dirs ...string) FSPolicy { return FSPolicy{Roots: realDirs(dirs)} }

func (f FSPolicy) WithReadOnly(dirs ...string) FSPolicy {
	f.ReadRoots = append(f.ReadRoots, realDirs(dirs)...)
	return f
}

func realDirs(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if r, err := filepath.EvalSymlinks(d); err == nil {
			d = r
		}
		out = append(out, filepath.Clean(d))
	}
	return out
}

func inside(path string, roots []string) bool {
	for _, root := range roots {
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (f FSPolicy) Readable(p string) (string, error) { return f.resolve(p, false) }

func (f FSPolicy) resolve(p string, write bool) (string, error) {
	if !filepath.IsAbs(p) {
		return "", &RPCError{Code: CodeInvalidParams, Message: "path must be absolute: " + p}
	}
	p = filepath.Clean(p)
	real := p
	rest := ""
	cur := p
	for {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			real = filepath.Join(r, rest)
			break
		}
		if _, err := os.Lstat(cur); err == nil {
			return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("access denied: %s is a broken link", cur)}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
	if inside(real, f.Roots) {
		return real, nil
	}
	if inside(real, f.ReadRoots) {
		if write {
			return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("access denied: %s is read-only", p)}
		}
		return real, nil
	}
	return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("access denied: %s is outside the bot's folders (%s)", p, strings.Join(f.Roots, ", "))}
}

const maxReadBytes = 10 << 20

func (f FSPolicy) ReadTextFile(path string, line, limit *int) (string, error) {
	if limit != nil && *limit < 1 {
		limit = nil
	}
	real, err := f.resolve(path, false)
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
	if !st.Mode().IsRegular() {
		return "", &RPCError{Code: CodeInvalidParams, Message: path + " is not a regular file"}
	}
	if st.Size() > maxReadBytes && line == nil && limit == nil {
		return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("file is too large (%d bytes); read it with line and limit", st.Size())}
	}
	file, err := os.Open(real)
	if err != nil {
		return "", err
	}
	defer file.Close()
	skip := 0
	if line != nil && *line > 1 {
		skip = *line - 1
	}
	return readLines(bufio.NewReaderSize(file, 64<<10), skip, limit)
}

func readLines(r *bufio.Reader, skip int, limit *int) (string, error) {
	var out strings.Builder
	for n := 0; limit == nil || n-skip < *limit; {
		part, err := r.ReadSlice('\n')
		if n >= skip {
			if out.Len()+len(part) > maxReadBytes {
				return "", &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("this part of the file is larger than %d MB; read fewer lines", maxReadBytes>>20)}
			}
			out.Write(part)
		}
		switch {
		case err == nil:
			n++
		case errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			return out.String(), nil
		default:
			return "", err
		}
	}
	return out.String(), nil
}

func (f FSPolicy) WriteTextFile(path, content string) error {
	real, err := f.resolve(path, true)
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
