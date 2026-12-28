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

type NamedRoot struct {
	Name string
	Root Root
}

type RootHit struct {
	Root string `json:"root"`
	SearchHit
}

func SearchAll(ctx context.Context, roots []NamedRoot, text string, limit int) (hits []RootHit, more bool) {
	hits = []RootHit{}
	words := strings.Fields(strings.ToLower(text))
	if len(words) == 0 {
		return hits, false
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 4)
	for _, r := range roots {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			res, err := Root{Dir: r.Root.Dir}.Search(ctx, SearchQuery{Text: text, NoHidden: true, Limit: limit})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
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
