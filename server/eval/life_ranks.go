package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"acorn/eval/life"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// lifeRanks asks how large the memory can grow before its search no longer
// finds what it holds. It needs no model: it takes the words that the bot
// really searched for in saved lives, and searches again with today's code in
// a copy of that memory, to which the notes of other lives are added.
//
//	go run ./eval life-ranks -add <lives of the other set> <life> <life>
func lifeRanks(args []string) error {
	fs := flag.NewFlagSet("life-ranks", flag.ExitOnError)
	add := fs.String("add", "", "lives whose notes fill the memory up, folders like …/r1, with commas")
	_ = fs.Parse(args)
	ctx := context.Background()

	var fill []string
	for _, dir := range strings.Split(*add, ",") {
		if dir == "" {
			continue
		}
		notes, err := lastNotes(ctx, dir)
		if err != nil {
			return err
		}
		fill = append(fill, notes...)
	}
	// Mixed, so that each step adds notes of every life.
	mixed := make([]string, 0, len(fill))
	for i := 0; i < 7; i++ {
		for j := i; j < len(fill); j += 7 {
			mixed = append(mixed, fill[j])
		}
	}
	sizes := []int{0}
	for n := 100; n < len(mixed); n *= 2 {
		sizes = append(sizes, n)
	}
	if len(mixed) > 0 {
		sizes = append(sizes, len(mixed))
	}
	type count struct{ of, held, top5, top20, notes int }
	sum := map[int]*count{}
	for _, dir := range fs.Args() {
		rec, err := life.LoadRecord(filepath.Join(dir, "life.json"))
		if err != nil {
			return err
		}
		s, err := life.Load(rec.Set)
		if err != nil {
			return err
		}
		asks := map[string]*life.Ask{}
		for _, a := range s.Asks {
			asks[a.ID] = a
		}
		for _, p := range s.Parts {
			for _, n := range sizes {
				st, bot, done, err := memoryCopy(ctx, filepath.Join(dir, fmt.Sprintf("d%02d", p.N)))
				if err != nil {
					break // this part was not lived
				}
				for i, text := range mixed[:n] {
					if err := st.CreateMemory(ctx, domain.Memory{ID: fmt.Sprint("fill", i), BotID: &bot, Kind: domain.MemoryFact, Content: text, Source: "bot", CreatedAt: s.Start, UpdatedAt: s.Start}); err != nil {
						done()
						return err
					}
				}
				c := sum[n]
				if c == nil {
					c = &count{}
					sum[n] = c
				}
				total, _ := st.CountMemories(ctx, bot)
				c.notes = max(c.notes, total)
				for _, ans := range rec.Answers {
					a := asks[ans.Ask]
					if a == nil || a.Part.N != p.N || len(a.Needs) != 1 || a.Kind == life.KindForget {
						continue
					}
					need := a.Needs[0]
					var queries []string
					for _, t := range ans.Tools {
						if _, in, ok := strings.Cut(t, "memory_search "); ok {
							var q struct {
								Query string `json:"query"`
							}
							if json.Unmarshal([]byte(in), &q) == nil && q.Query != "" {
								queries = append(queries, q.Query)
							}
						}
					}
					if len(queries) == 0 {
						continue
					}
					best := 0
					for _, q := range queries {
						found, err := st.SearchMemories(ctx, q, store.MemoryFilter{BotID: bot, IncludeShared: true, Limit: 5000})
						if err != nil {
							done()
							return err
						}
						for i, m := range found {
							if need.Fact.Values[need.Value].Re.MatchString(m.Content) && need.Fact.About().MatchString(m.Content) {
								if best == 0 || i+1 < best {
									best = i + 1
								}
								break
							}
						}
					}
					c.of++
					if best > 0 {
						c.held++
					}
					if best > 0 && best <= 5 {
						c.top5++
					}
					if best > 0 && best <= 20 {
						c.top20++
					}
				}
				done()
			}
		}
	}
	fmt.Println("| Notes added | Largest memory | Questions with a search | Some match | In the first 20 | In the first 5 |\n|---|---|---|---|---|---|")
	for _, n := range sizes {
		if c := sum[n]; c != nil && c.of > 0 {
			pc := func(x int) string { return fmt.Sprintf("%.0f%%", 100*float64(x)/float64(c.of)) }
			fmt.Printf("| %d | %d notes | %d | %s | %s | %s |\n", n, c.notes, c.of, pc(c.held), pc(c.top20), pc(c.top5))
		}
	}
	return nil
}

// memoryCopy opens a copy of the saved database of one part.
func memoryCopy(ctx context.Context, part string) (*store.Store, string, func(), error) {
	db := filepath.Join(part, "data", "acorn.db")
	if _, err := os.Stat(db); err != nil {
		return nil, "", nil, err
	}
	tmp, err := os.MkdirTemp("", "life-ranks")
	if err != nil {
		return nil, "", nil, err
	}
	clean := func() { _ = os.RemoveAll(tmp) }
	for _, end := range []string{"", "-wal"} {
		b, err := os.ReadFile(db + end)
		if err == nil {
			err = os.WriteFile(filepath.Join(tmp, "acorn.db"+end), b, 0o600)
		}
		if err != nil && end == "" {
			clean()
			return nil, "", nil, err
		}
	}
	st, err := store.Open(ctx, filepath.Join(tmp, "acorn.db"), nil)
	if err != nil {
		clean()
		return nil, "", nil, err
	}
	all, err := st.Memories(ctx, store.MemoryFilter{Limit: 1})
	bot := ""
	if err == nil && len(all) > 0 && all[0].BotID != nil {
		bot = *all[0].BotID
	}
	return st, bot, func() { _ = st.Close(); clean() }, nil
}

func lastNotes(ctx context.Context, dir string) ([]string, error) {
	parts, _ := filepath.Glob(filepath.Join(dir, "d[0-9][0-9]"))
	if len(parts) == 0 {
		return nil, fmt.Errorf("%s holds no saved part", dir)
	}
	st, _, done, err := memoryCopy(ctx, parts[len(parts)-1])
	if err != nil {
		return nil, err
	}
	defer done()
	all, err := st.Memories(ctx, store.MemoryFilter{Limit: 5000})
	var out []string
	for _, m := range all {
		out = append(out, m.Content)
	}
	return out, err
}
