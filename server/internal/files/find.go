package files

import (
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"acorn/internal/domain"
)

type Found struct {
	Handle string
	File   domain.FileEntry
	Line   int
}

var lineSuffix = regexp.MustCompile(`(?::(\d{1,7})(?::\d{1,7})?|#L(\d{1,7})(?:-L?\d{1,7})?)$`)

func (m *Manager) Find(handle, written string) (Found, bool) {
	p := strings.TrimSpace(written)
	p = strings.TrimPrefix(p, "file://")
	if p == "" || len(p) > 1024 || strings.ContainsAny(p, "\x00\n") {
		return Found{}, false
	}
	if f, ok := m.find(handle, p); ok {
		return f, true
	}
	if loc := lineSuffix.FindStringSubmatchIndex(p); loc != nil {
		f, ok := m.find(handle, p[:loc[0]])
		for _, i := range []int{2, 4} {
			if ok && loc[i] >= 0 {
				f.Line, _ = strconv.Atoi(p[loc[i]:loc[i+1]])
			}
		}
		return f, ok
	}
	return Found{}, false
}

func (m *Manager) find(handle, p string) (Found, bool) {
	rel := p
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		rel = strings.TrimPrefix(p, "~")
	case filepath.IsAbs(p):
		clean := filepath.Clean(p)
		if within(clean, m.SharedDir()) {
			rel, _ = filepath.Rel(m.SharedDir(), clean)
			handle = ""
			break
		}
		inBots, err := filepath.Rel(filepath.Join(m.dataDir, "bots"), clean)
		if err != nil {
			return Found{}, false
		}
		parts := strings.SplitN(filepath.ToSlash(inBots), "/", 3)
		if len(parts) < 2 || parts[1] != "home" || !ValidHandle(parts[0]) {
			return Found{}, false
		}
		handle, rel = parts[0], "/"
		if len(parts) == 3 {
			rel = parts[2]
		}
	}
	root := m.SharedRoot()
	if handle != "" {
		root = m.BotRoot(handle)
	}
	in, err := root.open()
	if err != nil {
		return Found{}, false
	}
	defer in.Close()
	at, err := in.find(rel)
	if err != nil {
		return Found{}, false
	}
	fi, err := at.stat()
	if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) {
		return Found{}, false
	}
	e := entry(path.Clean("/"+filepath.ToSlash(rel)), fi)
	if e.Path == "/" {
		e.Name = filepath.Base(at.path())
	}
	return Found{Handle: handle, File: e}, true
}
