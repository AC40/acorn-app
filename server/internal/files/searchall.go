package files

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"sync"
)

// NamedRoot is a root with its name in the API ("shared", "bot:<id>").
type NamedRoot struct {
	Name string
	Root Root
}

// RootHit is a hit of a search in several roots.
type RootHit struct {
	Root string `json:"root"`
	SearchHit
}

// SearchAll looks for files by name in several roots, the closest match on
// top. A bot's link to the shared folder is not followed, so that a shared
// file comes up once and not once for each bot. As in the app's lists, names
// that start with a dot are left out.
func SearchAll(ctx context.Context, roots []NamedRoot, text string, limit int) (hits []RootHit, more bool) {
	hits = []RootHit{}
	words := strings.Fields(strings.ToLower(text))
	if len(words) == 0 {
		return hits, false
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	// A few at a time: the disk is shared with the bots.
	slots := make(chan struct{}, 4)
	for _, r := range roots {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			res, err := Root{Dir: r.Root.Dir}.Search(ctx, SearchQuery{Text: text, NoHidden: true, Limit: limit})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				// A bot without a folder yet has no files. Of any other the user
				// must not read that there is nothing.
				more = more || !errors.Is(err, fs.ErrNotExist)
				return
			}
			more = more || res.Truncated
			for _, h := range res.Hits {
				hits = append(hits, RootHit{Root: r.Name, SearchHit: h})
			}
		})
	}
	wg.Wait()
	slices.SortStableFunc(hits, func(a, b RootHit) int {
		return cmp.Or(cmp.Compare(nameRank(a.SearchHit, words), nameRank(b.SearchHit, words)),
			b.ModifiedAt.Compare(a.ModifiedAt), cmp.Compare(a.Root+a.Path, b.Root+b.Path))
	})
	if limit > 0 && len(hits) > limit {
		hits, more = hits[:limit], true
	}
	return hits, more
}
