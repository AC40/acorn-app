package files

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
)

const (
	searchMaxHits    = 500
	searchMaxVisited = 200_000
	searchTextMax    = 2 << 20
	snippetMax       = 160
	SearchTime       = 4 * time.Second
)

type SearchQuery struct {
	Text     string
	Contents bool
	Path     string
	Limit    int
	NoHidden bool
}

type SearchHit struct {
	domain.FileEntry
	Line    int    `json:"line,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

type SearchResult struct {
	Hits      []SearchHit `json:"hits"`
	Truncated bool        `json:"truncated"`
}

var programDirs = []string{"node_modules", ".git", ".cache", ".npm", ".venv", "venv", "__pycache__"}

func (r Root) Search(ctx context.Context, q SearchQuery) (SearchResult, error) {
	res := SearchResult{Hits: []SearchHit{}}
	words := strings.Fields(strings.ToLower(q.Text))
	if len(words) == 0 {
		return res, nil
	}
	if q.Limit <= 0 || q.Limit > searchMaxHits {
		q.Limit = searchMaxHits
	}
	in, err := r.open()
	if err != nil {
		return res, err
	}
	defer in.Close()
	base := path.Clean("/" + q.Path)
	start, err := in.find(base)
	if err != nil {
		return res, err
	}
	if fi, err := start.stat(); err != nil {
		return res, err
	} else if !fi.IsDir() {
		return res, fs.ErrNotExist
	}
	var byName, byText []SearchHit
	res.Truncated = !in.walk(ctx, start, base, q.NoHidden, func(at place, p string, isDir bool) bool {
		var hit SearchHit
		named := matchesName(p, words)
		if !named {
			if !q.Contents || isDir {
				return true
			}
			var ok bool
			if hit.Line, hit.Snippet, ok = findText(at, q.Text); !ok {
				return true
			}
		}
		fi, err := at.stat()
		if err != nil {
			return true
		}
		hit.FileEntry = entry(p, fi)
		if named {
			byName = append(byName, hit)
		} else {
			byText = append(byText, hit)
		}
		return len(byName)+len(byText) <= q.Limit*4
	})
	rank(byName, byText, words)
	res.Hits = append(append(res.Hits, byName...), byText...)
	if len(res.Hits) > q.Limit {
		res.Hits, res.Truncated = res.Hits[:q.Limit], true
	}
	return res, nil
}

func (in folders) walk(ctx context.Context, start place, base string, noHidden bool, visit func(at place, p string, isDir bool) bool) bool {
	type dir struct {
		at place
		p  string
	}
	seen := map[string]bool{start.path(): true}
	visited := 0
	for queue := []dir{{start, base}}; len(queue) > 0; queue = queue[1:] {
		d := queue[0]
		des, err := d.at.readDir()
		if err != nil {
			continue
		}
		for _, de := range des {
			if visited++; visited > searchMaxVisited || ctx.Err() != nil {
				return false
			}
			if noHidden && strings.HasPrefix(de.Name(), ".") {
				continue
			}
			p := path.Join(d.p, de.Name())
			at, err := in.child(d.at, de, p)
			if err != nil {
				continue
			}
			isDir := de.IsDir()
			if de.Type()&fs.ModeSymlink != 0 {
				fi, err := at.stat()
				if err != nil {
					continue
				}
				isDir = fi.IsDir()
			}
			if full := at.path(); isDir && !slices.Contains(programDirs, de.Name()) && !seen[full] {
				seen[full] = true
				queue = append(queue, dir{at, p})
			}
			if !visit(at, p, isDir) {
				return false
			}
		}
	}
	return true
}

func rank(byName, byText []SearchHit, words []string) {
	newer := func(a, b SearchHit) int { return b.ModifiedAt.Compare(a.ModifiedAt) }
	slices.SortStableFunc(byName, func(a, b SearchHit) int {
		return cmp.Or(cmp.Compare(nameRank(a, words), nameRank(b, words)), newer(a, b))
	})
	slices.SortStableFunc(byText, newer)
}

func matchesName(p string, words []string) bool {
	p = strings.ToLower(p)
	name := path.Base(p)
	inName := false
	for _, w := range words {
		if !strings.Contains(p, w) {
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

func findText(at place, text string) (int, string, bool) {
	f, fi, err := at.open()
	if err != nil {
		return 0, "", false
	}
	defer f.Close()
	if !fi.Mode().IsRegular() || fi.Size() > searchTextMax {
		return 0, "", false
	}
	head := make([]byte, 1024)
	n, _ := io.ReadFull(f, head)
	if bytes.IndexByte(head[:n], 0) >= 0 {
		return 0, "", false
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
