package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"acorn/eval/life"
	"acorn/internal/domain"
	"acorn/internal/store"
)

func lifeRanks(args []string) {
	fs := flag.NewFlagSet("life-ranks", flag.ExitOnError)
	add := fs.String("add", "", "lives whose notes fill the memory up, folders like …/r1, with commas")
	_ = fs.Parse(args)
	ctx := context.Background()

	var fill []string
	for _, dir := range strings.FieldsFunc(*add, func(r rune) bool { return r == ',' }) {
		fill = append(fill, must(lastNotes(ctx, dir))...)
	}
	fill = spread(fill)
	sizes := []int{0}
	for n := 100; n < len(fill); n *= 2 {
		sizes = append(sizes, n)
	}
	if len(fill) > 0 {
		sizes = append(sizes, len(fill))
	}
	sums := make([]rankSum, len(sizes))
	for _, dir := range fs.Args() {
		l := must(readSearches(dir))
		for i, n := range sizes {
			if err := sums[i].addLife(ctx, l, fill[:n]); err != nil {
				fail(err.Error())
			}
		}
	}
	fmt.Print(ranksText(sizes, sums))
}

func spread(notes []string) []string {
	out := make([]string, 0, len(notes))
	for i := range 7 {
		for j := i; j < len(notes); j += 7 {
			out = append(out, notes[j])
		}
	}
	return out
}

type search struct {
	queries []string
	need    life.Need
}

type lifeSearches struct {
	dir   string
	start time.Time
	parts map[int][]search
}

func readSearches(dir string) (*lifeSearches, error) {
	rec, err := life.LoadRecord(filepath.Join(dir, "life.json"))
	if err != nil {
		return nil, err
	}
	s, err := life.Load(rec.Set)
	if err != nil {
		return nil, err
	}
	asks := map[string]*life.Ask{}
	for _, a := range s.Asks {
		asks[a.ID] = a
	}
	out := &lifeSearches{dir: dir, start: s.Start, parts: map[int][]search{}}
	for _, ans := range rec.Answers {
		a := asks[ans.Ask]
		if a == nil || len(a.Needs) != 1 || a.Kind == life.KindForget {
			continue
		}
		if q := queriesOf(ans); len(q) > 0 {
			out.parts[a.Part.N] = append(out.parts[a.Part.N], search{q, a.Needs[0]})
		}
	}
	return out, nil
}

func queriesOf(ans life.Answer) []string {
	var out []string
	for _, t := range ans.Tools {
		_, in, ok := strings.Cut(t, "memory_search ")
		var q struct {
			Query string `json:"query"`
		}
		if ok && json.Unmarshal([]byte(in), &q) == nil && q.Query != "" {
			out = append(out, q.Query)
		}
	}
	return out
}

type rankSum struct{ of, held, top5, top20, notes int }

func (c *rankSum) addLife(ctx context.Context, l *lifeSearches, more []string) error {
	for part, searches := range l.parts {
		if err := c.addPart(ctx, filepath.Join(l.dir, fmt.Sprintf("d%02d", part)), l.start, searches, more); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s part %d: %w", l.dir, part, err)
		}
	}
	return nil
}

func (c *rankSum) addPart(ctx context.Context, part string, start time.Time, searches []search, more []string) error {
	st, bot, done, err := memoryCopy(ctx, part)
	if err != nil {
		return err
	}
	defer done()
	for i, text := range more {
		if err := st.CreateMemory(ctx, domain.Memory{ID: fmt.Sprint("fill", i), BotID: &bot, Kind: domain.MemoryFact, Content: text, Source: "bot", CreatedAt: start, UpdatedAt: start}); err != nil {
			return err
		}
	}
	total, err := st.CountMemories(ctx, bot)
	if err != nil {
		return err
	}
	c.notes = max(c.notes, total)
	for _, s := range searches {
		rank, err := rankOf(ctx, st, bot, s)
		if err != nil {
			return err
		}
		c.count(rank)
	}
	return nil
}

func (c *rankSum) count(rank int) {
	c.of++
	if rank == 0 {
		return
	}
	c.held++
	if rank <= 20 {
		c.top20++
	}
	if rank <= 5 {
		c.top5++
	}
}

func rankOf(ctx context.Context, st *store.Store, bot string, s search) (int, error) {
	best := 0
	for _, q := range s.queries {
		found, err := st.SearchMemories(ctx, q, store.MemoryFilter{BotID: bot, IncludeShared: true, Limit: 5000})
		if err != nil {
			return 0, err
		}
		for i, m := range found {
			if s.need.Fact.Values[s.need.Value].Re.MatchString(m.Content) && s.need.Fact.About().MatchString(m.Content) {
				if best == 0 || i+1 < best {
					best = i + 1
				}
				break
			}
		}
	}
	return best, nil
}

func ranksText(sizes []int, sums []rankSum) string {
	var b strings.Builder
	b.WriteString("| Notes added | Largest memory | Questions with a search | Some match | In the first 20 | In the first 5 |\n|---|---|---|---|---|---|\n")
	for i, c := range sums {
		if c.of == 0 {
			continue
		}
		pc := func(x int) string { return fmt.Sprintf("%.0f%%", 100*float64(x)/float64(c.of)) }
		fmt.Fprintf(&b, "| %d | %d notes | %d | %s | %s | %s |\n", sizes[i], c.notes, c.of, pc(c.held), pc(c.top20), pc(c.top5))
	}
	return b.String()
}

func memoryCopy(ctx context.Context, part string) (_ *store.Store, bot string, done func(), err error) {
	tmp, err := os.MkdirTemp("", "life-ranks")
	if err != nil {
		return nil, "", nil, err
	}
	var st *store.Store
	clean := func() {
		if st != nil {
			_ = st.Close()
		}
		_ = os.RemoveAll(tmp)
	}
	defer func() {
		if err != nil {
			clean()
		}
	}()
	for _, name := range []string{"acorn.db", "acorn.db-wal"} {
		b, err := os.ReadFile(filepath.Join(part, "data", name))
		if name == "acorn.db-wal" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, "", nil, err
		}
		if err := os.WriteFile(filepath.Join(tmp, name), b, 0o600); err != nil {
			return nil, "", nil, err
		}
	}
	if st, err = store.Open(ctx, filepath.Join(tmp, "acorn.db"), nil); err != nil {
		return nil, "", nil, err
	}
	bots, err := st.Bots(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	if len(bots) != 1 {
		return nil, "", nil, fmt.Errorf("%s has %d bots, want the one of the life", part, len(bots))
	}
	return st, bots[0].ID, clean, nil
}

func lastNotes(ctx context.Context, dir string) ([]string, error) {
	parts, err := filepath.Glob(filepath.Join(dir, "d[0-9][0-9]"))
	if err != nil {
		return nil, err
	}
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
