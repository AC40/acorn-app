package files

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Limits of a scrub.
const (
	scrubNote    = 2 << 20   // bytes of a note
	scrubSession = 256 << 20 // bytes of an agent's session file
	scrubFiles   = 20000     // files that are looked at
	scrubMost    = 12        // notes that change without a "yes, all of them"
)

// noteKinds are the files in which a bot writes for itself.
var noteKinds = []string{".md", ".markdown", ".txt", ".org"}

// skipDirs hold programs and copies, not what a bot wrote.
var skipDirs = []string{"node_modules", "uploads", ".git", ".cache", ".npm", ".venv", "venv", "__pycache__"}

// ScrubHome passes the notes in a bot's home through clean and stores what
// comes back changed. Other files that hold it are only named: a program or a
// table can break, and the bot knows what it is. The same goes for the files
// of a repository, which others wrote, and for all of them when there are
// very many and the user has not said that they mean it (sure). Paths are
// relative.
func (m *Manager) ScrubHome(handle string, sure bool, clean func(string) (string, bool)) (changed, left []string) {
	home := m.HomeDir(handle)
	type note struct {
		rel, text string
		mode      os.FileMode
	}
	var notes []note
	var repos []string
	n := 0
	_ = filepath.WalkDir(home, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if p != home && slices.Contains(skipDirs, e.Name()) {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil && p != home {
				repos = append(repos, p+string(filepath.Separator))
			}
			return nil
		}
		if n++; n > scrubFiles {
			return filepath.SkipAll
		}
		text, mode, ok := readText(p, e, scrubNote)
		if !ok {
			return nil
		}
		out, hit := clean(text)
		if !hit {
			return nil
		}
		rel, _ := filepath.Rel(home, p)
		inRepo := slices.ContainsFunc(repos, func(r string) bool { return strings.HasPrefix(p, r) })
		if !inRepo && slices.Contains(noteKinds, strings.ToLower(filepath.Ext(p))) {
			notes = append(notes, note{rel, out, mode})
		} else {
			left = append(left, rel)
		}
		return nil
	})
	for _, x := range notes {
		if (sure || len(notes) <= scrubMost) && replaceFile(filepath.Join(home, x.rel), x.text, x.mode) == nil {
			changed = append(changed, x.rel)
		} else {
			left = append(left, x.rel)
		}
	}
	// What came with a message of the user, and what all bots share.
	for _, d := range []string{filepath.Join(home, "uploads"), m.SharedDir()} {
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			if n++; n > scrubFiles {
				return filepath.SkipAll
			}
			if text, _, ok := readText(p, e, scrubNote); ok {
				if _, hit := clean(text); hit {
					rel, _ := filepath.Rel(filepath.Dir(d), p)
					left = append(left, rel)
				}
			}
			return nil
		})
	}
	return changed, left
}

// ScrubSessions does the same with the files in which the bot's agents keep
// their sessions, and those of the safety check, which reads the chat along.
// No session of the bot that is still used may be among them. Sessions are
// lines of JSON; settings and sign-ins, which lie beside them, are not
// touched. It returns how many still hold it.
func (m *Manager) ScrubSessions(handle string, clean func(string) (string, bool)) (left int) {
	for _, dir := range []string{m.BotDir(handle), filepath.Join(m.dataDir, "review")} {
		_ = filepath.WalkDir(filepath.Join(dir, "agent-private"), func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || filepath.Ext(p) != ".jsonl" {
				return nil
			}
			text, mode, ok := readText(p, e, scrubSession)
			if !ok {
				return nil
			}
			if out, hit := cleanLines(text, clean); hit && replaceFile(p, out, mode) != nil {
				left++
			}
			return nil
		})
	}
	return left
}

func readText(p string, e fs.DirEntry, most int64) (string, os.FileMode, bool) {
	fi, err := e.Info()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > most {
		return "", 0, false
	}
	b, err := os.ReadFile(p)
	if err != nil || strings.IndexByte(string(b[:min(len(b), 8000)]), 0) >= 0 {
		return "", 0, false
	}
	return string(b), fi.Mode().Perm(), true
}

// cleanLines passes lines of JSON through clean. A line that was JSON stays
// JSON, also when what is to go stood there as a bare number.
func cleanLines(text string, clean func(string) (string, bool)) (string, bool) {
	lines, hit := strings.SplitAfter(text, "\n"), false
	for i, l := range lines {
		out, ok := clean(l)
		coded := strings.Contains(l, `\u`) // letters that clean cannot read there
		if (!ok && !coded) || !json.Valid([]byte(l)) {
			if ok {
				lines[i], hit = out, true
			}
			continue
		}
		if coded || !json.Valid([]byte(out)) {
			if out, ok = cleanJSON(l, clean); !ok {
				continue
			}
			out += "\n"
		}
		lines[i], hit = out, true
	}
	return strings.Join(lines, ""), hit
}

func cleanJSON(line string, clean func(string) (string, bool)) (string, bool) {
	d := json.NewDecoder(strings.NewReader(line))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return line, false
	}
	hit := false
	text := func(s string) string {
		out, ok := clean(s)
		hit = hit || ok
		return out
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return text(x)
		case json.Number:
			if _, ok := clean(x.String()); ok {
				hit = true
				return 0
			}
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, in := range x {
				out[text(k)] = walk(in)
			}
			return out
		}
		return v
	}
	b, err := json.Marshal(walk(v))
	return string(b), err == nil && hit
}

// replaceFile writes a file whole or not at all.
func replaceFile(p, text string, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(p), ".scrub-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(text)
	if e := f.Chmod(mode); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}
