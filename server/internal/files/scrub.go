package files

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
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

// Scrubbed says what a scrub did. Paths are relative.
type Scrubbed struct {
	Changed []string
	// Left still hold it.
	Left []string
	// NotChecked counts the files that nobody could look into: too large, not
	// readable, or too many.
	NotChecked int
}

// ScrubHome passes the notes in a bot's home through clean and stores what
// comes back changed. Other files that hold it are only named: a program or a
// table can break, and the bot knows what it is. The same goes for the files
// of a repository, which others wrote, and for all of them when there are
// very many and the user has not said that they mean it (sure).
func (m *Manager) ScrubHome(handle string, sure bool, clean func(string) (string, bool)) (res Scrubbed) {
	in, err := m.BotRoot(handle).open()
	if err != nil {
		slog.Warn("scrub: a home cannot be opened", "bot", handle, "error", err)
		return Scrubbed{NotChecked: 1}
	}
	defer in.Close()
	home, shared := in[0], in[1]
	type note struct {
		at   place
		text string
	}
	var notes []note
	var repos []string
	res.NotChecked = eachText(place{home, "."}, scrubNote, func(p string, isDir bool) bool {
		if !isDir {
			return true
		}
		if name := filepath.Base(p); name == "uploads" || slices.Contains(programDirs, name) {
			return false
		}
		if _, err := home.Lstat(filepath.Join(p, ".git")); err == nil && p != "." {
			repos = append(repos, p+string(filepath.Separator))
		}
		return true
	}, func(at place, text string) {
		out, hit := clean(text)
		if !hit {
			return
		}
		inRepo := slices.ContainsFunc(repos, func(r string) bool { return strings.HasPrefix(at.rel, r) })
		if !inRepo && slices.Contains(noteKinds, strings.ToLower(filepath.Ext(at.rel))) {
			notes = append(notes, note{at, out})
		} else {
			res.Left = append(res.Left, at.rel)
		}
	})
	for _, n := range notes {
		if (sure || len(notes) <= scrubMost) && n.at.save(strings.NewReader(n.text)) == nil {
			res.Changed = append(res.Changed, n.at.rel)
		} else {
			res.Left = append(res.Left, n.at.rel)
		}
	}
	// What came with a message of the user, and what all bots share.
	for _, d := range []struct {
		at     place
		prefix string
	}{{place{home, "uploads"}, ""}, {place{shared, "."}, "shared"}} {
		res.NotChecked += eachText(d.at, scrubNote, everything, func(at place, text string) {
			if _, hit := clean(text); hit {
				res.Left = append(res.Left, filepath.Join(d.prefix, at.rel))
			}
		})
	}
	return res
}

// ScrubSessions does the same with the files in which the bot's agents keep
// their sessions, and those of the safety check, which reads the chat along.
// No session of the bot that is still used may be among them. Sessions are
// lines of JSON; settings and sign-ins, which lie beside them, are not
// touched. It runs after the turn, when nobody waits for an answer: what it
// could not do is in the log.
func (m *Manager) ScrubSessions(handle string, clean func(string) (string, bool)) {
	left := 0
	for _, dir := range []string{m.BotDir(handle), filepath.Join(m.dataDir, "review")} {
		in, err := os.OpenRoot(filepath.Join(dir, "agent-private"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			left++
			continue
		}
		left += eachText(place{in, "."}, scrubSession, func(p string, isDir bool) bool {
			return isDir || filepath.Ext(p) == ".jsonl"
		}, func(at place, text string) {
			if out, hit := cleanLines(text, clean); hit && at.save(strings.NewReader(out)) != nil {
				left++
			}
		})
		in.Close()
	}
	if left > 0 {
		slog.Warn("scrub: session files can still hold what was forgotten", "bot", handle, "files", left)
	}
}

func everything(string, bool) bool { return true }

// eachText shows look the text files below a folder that want lets through.
// Links are not followed. It returns how many files it could not look into.
func eachText(dir place, most int64, want func(p string, isDir bool) bool, look func(at place, text string)) (notChecked int) {
	n := 0
	_ = fs.WalkDir(dir.in.FS(), dir.rel, func(p string, e fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			notChecked++
			return nil
		case !want(p, e.IsDir()):
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case !e.Type().IsRegular():
			return nil
		}
		if n++; n > scrubFiles {
			notChecked++
			return nil
		}
		at := place{dir.in, p}
		text, err := at.readText(most)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			notChecked++
		} else if text != "" {
			look(at, text)
		}
		return nil
	})
	return notChecked
}

// readText reads a file that is text. Another one gives "", a text of more
// than most bytes an error.
func (p place) readText(most int64) (string, error) {
	f, fi, err := p.open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	if !fi.Mode().IsRegular() {
		return "", nil
	}
	b, err := io.ReadAll(io.LimitReader(f, 8000))
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		return "", err
	}
	if fi.Size() > most {
		return "", fmt.Errorf("%s is larger than %d MB", p.rel, most>>20)
	}
	rest, err := io.ReadAll(f)
	return string(b) + string(rest), err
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
