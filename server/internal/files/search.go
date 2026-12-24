package files

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
)

// Limits of one search: it runs while the user types.
const (
	searchMaxHits    = 500
	searchMaxVisited = 200_000
	searchTextMax    = 2 << 20 // larger files are not read
	snippetMax       = 160
)

// SearchQuery says what to look for below a folder.
type SearchQuery struct {
	Text string
	// Contents also looks inside text files.
	Contents bool
	// Path is the folder to start in ("/" = the whole root).
	Path  string
	Limit int
}

// SearchHit is a file or folder whose name or text matches.
type SearchHit struct {
	domain.FileEntry
	// Line and Snippet are set when the text matched, not the name.
	Line    int    `json:"line,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

// SearchResult is the answer to a search.
type SearchResult struct {
	Hits []SearchHit `json:"hits"`
	// Truncated: there is more than was looked at or returned.
	Truncated bool `json:"truncated"`
}

// skipSearch are folders full of files nobody looks for by name.
var skipSearch = map[string]bool{"node_modules": true, ".git": true, ".cache": true, "__pycache__": true, ".venv": true, ".npm": true}

// Search looks for q below a folder: every word must be in the path. Links
// are not followed, except the bot's link to the shared folder. It stops
// when ctx ends and returns what it has.
func (r Root) Search(ctx context.Context, q SearchQuery) (SearchResult, error) {
	res := SearchResult{Hits: []SearchHit{}}
	words := strings.Fields(strings.ToLower(q.Text))
	if len(words) == 0 {
		return res, nil
	}
	if q.Limit <= 0 || q.Limit > searchMaxHits {
		q.Limit = searchMaxHits
	}
	base := path.Clean("/" + q.Path)
	start, err := r.Resolve(base)
	if err != nil {
		return res, err
	}
	if fi, err := os.Stat(start); err != nil {
		return res, err
	} else if !fi.IsDir() {
		return res, fs.ErrNotExist
	}
	type dir struct{ full, rel string }
	seen := map[string]bool{start: true}
	queue := []dir{{start, base}}
	visited := 0
	var byName, byText []SearchHit
	for len(queue) > 0 && !res.Truncated {
		d := queue[0]
		queue = queue[1:]
		des, err := os.ReadDir(d.full)
		if err != nil {
			continue
		}
		for _, de := range des {
			if visited++; visited > searchMaxVisited || ctx.Err() != nil {
				res.Truncated = true
				break
			}
			full, rel := filepath.Join(d.full, de.Name()), path.Join(d.rel, de.Name())
			var fi fs.FileInfo
			isDir := de.IsDir()
			if de.Type()&fs.ModeSymlink != 0 {
				// Only links to a folder this root may show are followed.
				real, err := filepath.EvalSymlinks(full)
				if err != nil || !r.allowed(real) {
					continue
				}
				if fi, err = os.Stat(real); err != nil {
					continue
				}
				if isDir = fi.IsDir(); isDir {
					full = real
				}
			}
			if isDir && !skipSearch[de.Name()] && !seen[full] {
				seen[full] = true
				queue = append(queue, dir{full, rel})
			}
			named := matchesName(rel, de.Name(), words)
			if !named && (!q.Contents || isDir) {
				continue
			}
			if fi == nil {
				if fi, err = de.Info(); err != nil {
					continue
				}
			}
			hit := SearchHit{FileEntry: entry(rel, fi)}
			hit.Name = de.Name()
			if named {
				byName = append(byName, hit)
			} else if line, snippet, ok := findText(full, fi, q.Text); ok {
				hit.Line, hit.Snippet = line, snippet
				byText = append(byText, hit)
			}
			if len(byName)+len(byText) > q.Limit*4 {
				res.Truncated = true
				break
			}
		}
	}
	// Names first, the closest match on top.
	sort.SliceStable(byName, func(i, j int) bool {
		a, b := nameRank(byName[i], words), nameRank(byName[j], words)
		if a != b {
			return a < b
		}
		return byName[i].ModifiedAt.After(byName[j].ModifiedAt)
	})
	sort.SliceStable(byText, func(i, j int) bool { return byText[i].ModifiedAt.After(byText[j].ModifiedAt) })
	res.Hits = append(append(res.Hits, byName...), byText...)
	if len(res.Hits) > q.Limit {
		res.Hits, res.Truncated = res.Hits[:q.Limit], true
	}
	return res, nil
}

// matchesName: every word is in the path, and at least one in the name.
func matchesName(rel, name string, words []string) bool {
	rel, name = strings.ToLower(rel), strings.ToLower(name)
	inName := false
	for _, w := range words {
		if !strings.Contains(rel, w) {
			return false
		}
		inName = inName || strings.Contains(name, w)
	}
	return inName
}

func nameRank(h SearchHit, words []string) int {
	name := strings.ToLower(h.Name)
	switch w := strings.Join(words, " "); {
	case name == w || strings.TrimSuffix(name, path.Ext(name)) == w:
		return 0
	case strings.HasPrefix(name, words[0]):
		return 1
	}
	return 2
}

// findText looks for text in a file and returns the first line with it.
func findText(full string, fi fs.FileInfo, text string) (int, string, bool) {
	if !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > searchTextMax {
		return 0, "", false
	}
	f, err := os.Open(full)
	if err != nil {
		return 0, "", false
	}
	defer f.Close()
	head := make([]byte, 1024)
	n, _ := io.ReadFull(f, head)
	if bytes.IndexByte(head[:n], 0) >= 0 {
		return 0, "", false // not text
	}
	want := strings.ToLower(strings.TrimSpace(text))
	sc := bufio.NewScanner(io.MultiReader(bytes.NewReader(head[:n]), f))
	sc.Buffer(make([]byte, 64<<10), searchTextMax)
	for i := 1; sc.Scan(); i++ {
		l := sc.Text()
		if at := strings.Index(strings.ToLower(l), want); at >= 0 {
			return i, snippet(l, at), true
		}
	}
	return 0, "", false
}

// snippet cuts a long line down to the part around at.
func snippet(l string, at int) string {
	if !utf8.ValidString(l) {
		l = strings.ToValidUTF8(l, "")
	}
	from := max(0, min(at, len(l))-snippetMax/3)
	for from > 0 && from < len(l) && !utf8.RuneStart(l[from]) {
		from--
	}
	out := strings.TrimSpace(domain.Truncate(l[from:], snippetMax))
	if from > 0 {
		out = "…" + out
	}
	return out
}

// SearchTime is how long a search may take.
const SearchTime = 4 * time.Second
